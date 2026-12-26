package warp

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"slices"

	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

// Shadowrocket has its own opt-in policy. Clash's tables never supply these
// bindings, and a missing key on an older installation means no bindings.
const (
	ShadowrocketChainSetting         = "subShadowrocketChains"
	ShadowrocketWarpOnlyChainSetting = "subShadowrocketWarpOnlyChains"
)

var (
	errShadowrocketInvalid = errors.New("shadowrocket_chain_invalid")
	errShadowrocketProfile = errors.New("shadowrocket_chain_profile")
	errShadowrocketTarget  = errors.New("shadowrocket_chain_target")
	errShadowrocketInUse   = errors.New("shadowrocket_chain_in_use")
)

type ShadowrocketTarget chainTarget

// Require exactly profile_id plus one destination. The usual struct decoder
// would silently accept case aliases, duplicate fields and explicit nulls.
func (t *ShadowrocketTarget) UnmarshalJSON(raw []byte) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return errShadowrocketInvalid
	}
	var row ShadowrocketTarget
	fields := map[string]*uint{"profile_id": &row.ProfileID, "node_id": &row.NodeID, "inbound_id": &row.InboundID}
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		dst := fields[name]
		if err != nil || !ok || dst == nil || *dst != 0 || d.Decode(dst) != nil || *dst == 0 {
			return errShadowrocketInvalid
		}
	}
	if row.ProfileID == 0 || (row.NodeID == 0) == (row.InboundID == 0) {
		return errShadowrocketInvalid
	}
	*t = row
	return nil
}

func parseShadowrocketChains(raw string) ([]ShadowrocketTarget, error) {
	var rows []ShadowrocketTarget
	if json.Unmarshal([]byte(raw), &rows) != nil || rows == nil {
		return nil, errShadowrocketInvalid
	}
	seen := make(map[[2]uint]bool, len(rows))
	for _, r := range rows {
		target := [2]uint{r.NodeID, r.InboundID}
		if seen[target] {
			return nil, errShadowrocketInvalid
		}
		seen[target] = true
	}
	return rows, nil
}

// Read both scopes in the same statement. Moving a binding between scopes
// must never produce an intermediate view without a required route. Keep
// references even when a profile or destination becomes unavailable.
func ShadowrocketChainBindings(db *gorm.DB) ([]ShadowrocketTarget, []ShadowrocketTarget, error) {
	var settings []model.Setting
	keys := []string{ShadowrocketChainSetting, ShadowrocketWarpOnlyChainSetting}
	if err := db.Where("key IN ?", keys).Limit(3).Find(&settings).Error; err != nil {
		return nil, nil, err
	}
	values := make(map[string]string, len(settings))
	for _, setting := range settings {
		if _, exists := values[setting.Key]; exists {
			return nil, nil, errShadowrocketInvalid
		}
		values[setting.Key] = setting.Value
	}
	common, err := chainRows(values, ShadowrocketChainSetting, []ShadowrocketTarget{})
	if err != nil {
		return nil, nil, err
	}
	conditional, err := chainRows(values, ShadowrocketWarpOnlyChainSetting, []ShadowrocketTarget{})
	if err != nil || !distinctScopes(common, conditional) {
		return nil, nil, errShadowrocketInvalid
	}
	return common, conditional, nil
}

func chainRows(values map[string]string, key string, fallback []ShadowrocketTarget) ([]ShadowrocketTarget, error) {
	if raw, present := values[key]; present {
		return parseShadowrocketChains(raw)
	}
	return fallback, nil
}

func distinctScopes(common, conditional []ShadowrocketTarget) bool {
	nodes := make(map[uint]bool, len(common))
	for _, row := range common {
		nodes[row.NodeID] = true
	}
	for _, row := range conditional {
		if row.NodeID == 0 || nodes[row.NodeID] {
			return false
		}
	}
	return true
}

func ShadowrocketChains(db *gorm.DB) ([]ShadowrocketTarget, error) {
	common, _, err := ShadowrocketChainBindings(db)
	return common, err
}

func ShadowrocketWarpOnlyChains(db *gorm.DB) ([]ShadowrocketTarget, error) {
	_, conditional, err := ShadowrocketChainBindings(db)
	return conditional, err
}

func ValidateShadowrocketChains(tx *gorm.DB, raw string) (string, error) {
	patch := map[string]string{ShadowrocketChainSetting: raw}
	if err := NormalizeShadowrocketBindings(tx, patch); err != nil {
		return "", err
	}
	return patch[ShadowrocketChainSetting], nil
}

// Validate the final state before writing either field. Existing unavailable
// pairs survive a partial edit. A scope change counts as a new assignment.
func NormalizeShadowrocketBindings(tx *gorm.DB, patch map[string]string) error {
	_, _, err := PrepareShadowrocketBindings(tx, patch)
	return err
}

// PrepareShadowrocketBindings validates and normalizes a draft without writes.
// Preview and save must apply the same checks to both scopes.
func PrepareShadowrocketBindings(tx *gorm.DB, patch map[string]string) ([]ShadowrocketTarget, []ShadowrocketTarget, error) {
	oldCommon, oldConditional, err := ShadowrocketChainBindings(tx)
	if err != nil {
		return nil, nil, err
	}
	common, err := chainRows(patch, ShadowrocketChainSetting, oldCommon)
	if err != nil {
		return nil, nil, err
	}
	conditional, err := chainRows(patch, ShadowrocketWarpOnlyChainSetting, oldConditional)
	if err != nil || !distinctScopes(common, conditional) {
		return nil, nil, errShadowrocketInvalid
	}
	if err := normalizeScope(tx, patch, ShadowrocketChainSetting, common, oldCommon); err != nil {
		return nil, nil, err
	}
	if err := normalizeScope(tx, patch, ShadowrocketWarpOnlyChainSetting, conditional, oldConditional); err != nil {
		return nil, nil, err
	}
	return common, conditional, nil
}

func normalizeScope(tx *gorm.DB, patch map[string]string, key string, rows, current []ShadowrocketTarget) error {
	if _, present := patch[key]; !present {
		return nil
	}
	unchanged := make(map[ShadowrocketTarget]bool, len(current))
	for _, previous := range current {
		unchanged[previous] = true
	}
	profiles := map[uint]bool{}
	var nodes, inbounds []uint
	for _, row := range rows {
		if unchanged[row] {
			continue
		}
		profiles[row.ProfileID] = true
		if row.NodeID != 0 {
			nodes = append(nodes, row.NodeID)
		} else {
			inbounds = append(inbounds, row.InboundID)
		}
	}
	if err := checkShadowrocketProfiles(tx, slices.Collect(maps.Keys(profiles))); err != nil {
		return err
	}
	if err := checkShadowrocketNodes(tx, nodes); err != nil {
		return err
	}
	local := tx.Where("enable = ? AND type = ?", true, "vless")
	if err := checkIDs(local, &model.Inbound{}, inbounds); err != nil {
		return errShadowrocketTarget
	}
	data, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	patch[key] = string(data)
	return nil
}

func checkShadowrocketProfiles(tx *gorm.DB, ids []uint) error {
	if len(ids) == 0 {
		return nil
	}
	var profiles []model.WarpProfile
	if err := tx.Where("id IN ?", ids).Find(&profiles).Error; err != nil {
		return err
	}
	if len(profiles) != len(ids) {
		return errShadowrocketProfile
	}
	for _, p := range profiles {
		var o Options
		if json.Unmarshal(p.Options, &o) != nil || o.validate() != nil || !o.UDP || len(o.awg()) == 0 {
			return errShadowrocketProfile
		}
	}
	return nil
}

func checkShadowrocketNodes(tx *gorm.DB, ids []uint) error {
	if len(ids) == 0 {
		return nil
	}
	eligible := tx.Model(&model.NodeInbound{}).Select("node_id").Where("enable = ? AND retired = ? AND type = ?", true, false, "vless")
	var nodes []model.Node
	err := tx.Select("id", "agent_protocol", "assignment_mode", "template_target_version").Where("id IN ? AND enable = ? AND id IN (?)", ids, true, eligible).Find(&nodes).Error
	if err != nil {
		return err
	}
	if len(nodes) != len(ids) {
		return errShadowrocketTarget
	}
	for _, n := range nodes {
		if !n.Managed() {
			return errShadowrocketTarget
		}
	}
	return nil
}

// GuardShadowrocketRemoval runs before any cascading changes. Renaming a
// profile or target is safe because the references use numeric identifiers.
func GuardShadowrocketRemoval(tx *gorm.DB, ref ShadowrocketTarget) error {
	common, conditional, err := ShadowrocketChainBindings(tx)
	if err != nil {
		return err
	}
	for _, row := range append(common, conditional...) {
		if ref.ProfileID != 0 && row.ProfileID == ref.ProfileID || ref.NodeID != 0 && row.NodeID == ref.NodeID || ref.InboundID != 0 && row.InboundID == ref.InboundID {
			return errShadowrocketInUse
		}
	}
	return nil
}
