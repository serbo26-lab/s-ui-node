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
const ShadowrocketChainSetting = "subShadowrocketChains"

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

// ShadowrocketChains returns the mandatory bindings even when a profile or
// target becomes unavailable. Filtering them here would permit a direct route.
// Conflicting settings are not resolved by selecting an arbitrary database row.
func ShadowrocketChains(db *gorm.DB) ([]ShadowrocketTarget, error) {
	var values []string
	if err := db.Model(&model.Setting{}).Where("key = ?", ShadowrocketChainSetting).Limit(2).Pluck("value", &values).Error; err != nil {
		return nil, err
	}
	switch len(values) {
	case 0:
		return []ShadowrocketTarget{}, nil
	case 1:
		return parseShadowrocketChains(values[0])
	default:
		return nil, errShadowrocketInvalid
	}
}

// ValidateShadowrocketChains checks an explicit settings edit in its save
// transaction. Eligibility of a client or registration is checked at render time.
func ValidateShadowrocketChains(tx *gorm.DB, raw string) (string, error) {
	rows, err := parseShadowrocketChains(raw)
	if err != nil {
		return "", err
	}
	// Do not choose one row of an ambiguous stored policy, even for an
	// explicit save. Existing pairs remain mandatory during an outage.
	current, err := ShadowrocketChains(tx)
	if err != nil {
		return "", err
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
	if err = checkShadowrocketProfiles(tx, slices.Collect(maps.Keys(profiles))); err != nil {
		return "", err
	}
	if err = checkShadowrocketNodes(tx, nodes); err != nil {
		return "", err
	}
	local := tx.Where("enable = ? AND type = ?", true, "vless")
	if err = checkIDs(local, &model.Inbound{}, inbounds); err != nil {
		return "", errShadowrocketTarget
	}
	data, err := json.Marshal(rows)
	return string(data), err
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
	rows, err := ShadowrocketChains(tx)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if ref.ProfileID != 0 && row.ProfileID == ref.ProfileID || ref.NodeID != 0 && row.NodeID == ref.NodeID || ref.InboundID != 0 && row.InboundID == ref.InboundID {
			return errShadowrocketInUse
		}
	}
	return nil
}
