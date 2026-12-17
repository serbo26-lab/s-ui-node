package warp

import (
	"encoding/json"
	"errors"
	"slices"

	"github.com/alireza0/s-ui/antiabuse/engine"
	ipmodel "github.com/alireza0/s-ui/antiabuse/model"
	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

const byPair = "client_id = ? AND profile_id = ?"

type Policy struct {
	Limit  uint32 `json:"limit"`
	Source string `json:"source"`
}

func EffectivePolicy(db *gorm.DB, client model.Client) (Policy, error) {
	var settings ipmodel.Settings
	var rule ipmodel.ClientRule
	var group ipmodel.GroupRule
	if err := db.Where("id = 1").Find(&settings).Error; err != nil {
		return Policy{}, err
	}
	if err := db.Where("client_id = ? AND created_at = ?", client.Id, client.CreatedAt).Find(&rule).Error; err != nil {
		return Policy{}, err
	}
	if err := db.Where("`group` = ?", client.Group).Find(&group).Error; err != nil {
		return Policy{}, err
	}
	groups := map[string]uint32{}
	var override *uint32
	source := "default"
	if group.Group != "" {
		groups[group.Group] = group.Limit
		source = "group"
	}
	if rule.ClientID != 0 {
		override = &rule.Limit
		source = "client"
	}
	return Policy{engine.EffectiveLimit(client.Group, override, groups, settings.DefaultLimit), source}, nil
}

func Hydrate(db *gorm.DB, clients []model.Client) error {
	ids := make([]uint, len(clients))
	for i, c := range clients {
		ids[i] = c.Id
	}
	if len(ids) == 0 {
		return nil
	}
	var rows []model.WarpAssignment
	if err := db.Where("client_id IN ?", ids).Order("profile_id").Find(&rows).Error; err != nil {
		return err
	}
	grouped := map[uint][]uint{}
	for _, a := range rows {
		grouped[a.ClientID] = append(grouped[a.ClientID], a.ProfileID)
	}
	for i := range clients {
		values := append([]uint{}, grouped[clients[i].Id]...)
		clients[i].WarpProfiles = &values
	}
	return nil
}

func checkIDs(tx *gorm.DB, table any, ids []uint) error {
	if len(ids) == 0 {
		return nil
	}
	var count int64
	if err := tx.Model(table).Where("id IN ?", ids).Count(&count).Error; err != nil {
		return err
	}
	if int64(len(ids)) != count || slices.Contains(ids, uint(0)) {
		return errors.New("warp_reference")
	}
	return nil
}

// An omitted field preserves the assignments. An explicit [] detaches them.
// Successful registrations survive both detach and profile deletion.
func SaveAssignments(tx *gorm.DB, client *model.Client) error {
	if client.WarpProfiles != nil {
		ids := *client.WarpProfiles
		if err := checkIDs(tx, &model.WarpProfile{}, ids); err != nil {
			return err
		}
		remove := tx.Where("client_id = ?", client.Id)
		if len(ids) > 0 {
			remove = remove.Where("profile_id NOT IN ?", ids)
		}
		if err := remove.Delete(&model.WarpAssignment{}).Error; err != nil {
			return err
		}
		for _, id := range ids {
			a := model.WarpAssignment{ClientID: client.Id, ProfileID: id}
			if err := tx.Where(byPair, client.Id, id).FirstOrCreate(&a).Error; err != nil {
				return err
			}
		}
	}
	return tx.Model(&model.WarpAssignment{}).Where("client_id = ? AND cursor = 0", client.Id).Update("cursor", 1).Error
}

func DeleteClients(tx *gorm.DB, ids []uint) error {
	for _, row := range []any{&model.WarpAssignment{}, &model.WarpRegistration{}} {
		if err := tx.Where("client_id IN ?", ids).Delete(row).Error; err != nil {
			return err
		}
	}
	return nil
}

const ChainSetting = "warpChains"

func ChainSettings(db *gorm.DB) (string, error) {
	var rows = []model.WarpChain{}
	if err := db.Order("profile_id, node_id").Find(&rows).Error; err != nil {
		return "", err
	}
	raw, err := json.Marshal(rows)
	return string(raw), err
}

// A chain has exactly one profile source and one node target. Neither end
// can refer to another chain, group, arbitrary proxy or server endpoint.
func SaveChains(tx *gorm.DB, value string) error {
	var rows []model.WarpChain
	if json.Unmarshal([]byte(value), &rows) != nil || rows == nil {
		return errors.New("warp_reference")
	}
	profiles, nodes := map[uint]bool{}, map[uint]bool{}
	seen := map[model.WarpChain]bool{}
	for _, row := range rows {
		if seen[row] {
			return errors.New("warp_reference")
		}
		seen[row] = true
		profiles[row.ProfileID] = true
		nodes[row.NodeID] = true
	}
	var pids, nids []uint
	for id := range profiles {
		pids = append(pids, id)
	}
	for id := range nodes {
		nids = append(nids, id)
	}
	if err := checkIDs(tx, &model.WarpProfile{}, pids); err != nil {
		return err
	}
	if err := checkIDs(tx, &model.Node{}, nids); err != nil {
		return err
	}
	if err := tx.Where("1 = 1").Delete(&model.WarpChain{}).Error; err != nil {
		return err
	}
	if len(rows) > 0 {
		return tx.Create(&rows).Error
	}
	return nil
}
