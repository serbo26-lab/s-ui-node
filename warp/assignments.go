package warp

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"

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

func (p Policy) fixed() bool {
	return p.Source == "single" || p.Source == "fixed"
}

func EffectivePolicy(db *gorm.DB, client model.Client) (Policy, error) {
	registration, err := ReadRegistrationPolicy(db)
	if err != nil {
		return Policy{}, err
	}
	if !registration.ByIP {
		source := "fixed"
		if registration.FixedCount == 1 {
			source = "single"
		}
		return Policy{Limit: registration.FixedCount, Source: source}, nil
	}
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
	now := time.Now().Unix()
	if expired(client, now) {
		if err := QueueExpired(tx, now, client.Id); err != nil {
			return err
		}
	}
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
			result := tx.Where(byPair, client.Id, id).FirstOrCreate(&a)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected > 0 {
				if err := tx.Where(byPair, client.Id, id).Where("error = ? AND action = ''", removedSlot).Delete(&model.WarpRegistration{}).Error; err != nil {
					return err
				}
			}
		}
	}
	return tx.Model(&model.WarpAssignment{}).Where("client_id = ? AND cursor = 0", client.Id).Update("cursor", 1).Error
}

func DeleteClients(tx *gorm.DB, ids []uint) error {
	if len(ids) == 0 {
		return nil
	}
	if err := QueueExpired(tx, time.Now().Unix(), ids...); err != nil {
		return err
	}
	if err := preservePendingRevocations(tx, ids); err != nil {
		return err
	}
	for _, row := range []any{&model.WarpAssignment{}, &model.WarpRegistration{}} {
		if err := tx.Where("client_id IN ?", ids).Delete(row).Error; err != nil {
			return err
		}
	}
	return nil
}

const ChainSetting = "warpChains"

type chainTarget struct {
	ProfileID uint `json:"profile_id"`
	NodeID    uint `json:"node_id,omitempty"`
	InboundID uint `json:"inbound_id,omitempty"`
}

func ChainSettings(db *gorm.DB) (string, error) {
	var nodes []model.WarpChain
	var local []model.WarpInboundChain
	if err := db.Order("profile_id, node_id").Find(&nodes).Error; err != nil {
		return "", err
	}
	if err := db.Order("profile_id, inbound_id").Find(&local).Error; err != nil {
		return "", err
	}
	rows := make([]chainTarget, 0, len(nodes)+len(local))
	for _, r := range nodes {
		rows = append(rows, chainTarget{ProfileID: r.ProfileID, NodeID: r.NodeID})
	}
	for _, r := range local {
		rows = append(rows, chainTarget{ProfileID: r.ProfileID, InboundID: r.InboundID})
	}
	raw, err := json.Marshal(rows)
	return string(raw), err
}

func SaveChains(tx *gorm.DB, value string) error {
	var rows []chainTarget
	if json.Unmarshal([]byte(value), &rows) != nil || rows == nil {
		return errors.New("warp_reference")
	}
	var nodes []model.WarpChain
	var local []model.WarpInboundChain
	profiles, nids, iids := map[uint]bool{}, map[uint]bool{}, map[uint]bool{}
	seen := map[chainTarget]bool{}
	for _, row := range rows {
		if seen[row] || (row.NodeID == 0) == (row.InboundID == 0) {
			return errors.New("warp_reference")
		}
		seen[row] = true
		profiles[row.ProfileID] = true
		if row.NodeID != 0 {
			nids[row.NodeID] = true
			nodes = append(nodes, model.WarpChain{ProfileID: row.ProfileID, NodeID: row.NodeID})
		} else {
			iids[row.InboundID] = true
			local = append(local, model.WarpInboundChain{ProfileID: row.ProfileID, InboundID: row.InboundID})
		}
	}
	for table, ids := range map[any]map[uint]bool{&model.WarpProfile{}: profiles, &model.Node{}: nids, &model.Inbound{}: iids} {
		if err := checkIDs(tx, table, slices.Collect(maps.Keys(ids))); err != nil {
			return err
		}
	}
	if err := replaceChains(tx, nodes); err != nil {
		return err
	}
	return replaceChains(tx, local)
}

func replaceChains[T any](tx *gorm.DB, rows []T) error {
	if err := tx.Where("1 = 1").Delete(new(T)).Error; err != nil {
		return err
	}
	if len(rows) > 0 {
		return tx.Create(&rows).Error
	}
	return nil
}
