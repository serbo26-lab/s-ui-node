package service

import (
	"encoding/json"

	ipcontrol "github.com/alireza0/s-ui/antiabuse/panel"
	"github.com/alireza0/s-ui/core"
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

// The panel owns local inbounds. Build the login index once per configuration
// change, outside the data path. Keep disabled clients in the index so quota
// resets can reactivate an existing assignment without changing its identity.
func localTrafficOwners(tx *gorm.DB) (core.TrafficOwners, error) {
	var listeners []model.Inbound
	if err := tx.Select("id", "tag", "type", "options").Where("enable = ?", true).Find(&listeners).Error; err != nil {
		return nil, err
	}
	inbounds := make(map[uint]model.Inbound, len(listeners))
	for _, listener := range listeners {
		inbounds[listener.Id] = listener
	}
	owners := core.TrafficOwners{}
	if len(listeners) == 0 {
		return owners, nil
	}
	var clients []model.Client
	err := tx.Select("id", "name", "created_at", "inbounds", "config").FindInBatches(&clients, 250, func(_ *gorm.DB, _ int) error {
		for _, c := range clients {
			indexTrafficOwner(owners, inbounds, c)
		}
		return nil
	}).Error
	return owners, err
}

func indexTrafficOwner(owners core.TrafficOwners, inbounds map[uint]model.Inbound, c model.Client) {
	var ids []uint
	var credentials map[string]json.RawMessage
	if json.Unmarshal(c.Inbounds, &ids) != nil || len(ids) == 0 || json.Unmarshal(c.Config, &credentials) != nil {
		return
	}
	owner := core.TrafficOwner{ID: c.Id, CreatedAt: c.CreatedAt, Name: c.Name}
	for _, id := range ids {
		inbound, ok := inbounds[id]
		if !ok {
			continue
		}
		name := ipcontrol.LocalLogin(inbound, credentials)
		if name == "" {
			continue
		}
		key := core.TrafficLogin{Inbound: inbound.Tag, Login: name}
		if previous, exists := owners[key]; exists && previous != owner {
			owners[key] = core.TrafficOwner{}
		} else {
			owners[key] = owner
		}
	}
}

func startPanelCore(raw []byte) error {
	owners, err := localTrafficOwners(database.GetDB())
	if err != nil {
		return err
	}
	return corePtr.StartWithOwners(raw, owners)
}

// Resolve current display names, counters and period boundaries in the same
// transaction as the charges, with one query per batch.
// A deleted client's final bytes cannot migrate to a successor with its name.
func currentTrafficNames(tx *gorm.DB, batch []model.Stats) ([]model.Stats, map[uint]model.Client, error) {
	unique := map[uint]bool{}
	var ids []uint
	for _, row := range batch {
		if row.Resource == "user" && row.OwnerID != 0 && !unique[row.OwnerID] {
			ids = append(ids, row.OwnerID)
			unique[row.OwnerID] = true
		}
	}
	clients := map[uint]model.Client{}
	for len(ids) > 0 {
		size := min(len(ids), statsInsertBatch)
		var rows []model.Client
		if err := tx.Select("id", "created_at", "name", "usage_start_ns", "up", "down", "total_up", "total_down",
			"delay_start", "auto_reset", "reset_days", "next_reset").
			Where(whereClientIDs, ids[:size]).Find(&rows).Error; err != nil {
			return nil, nil, err
		}
		for _, row := range rows {
			clients[row.Id] = row
		}
		ids = ids[size:]
	}
	current := batch[:0]
	for _, row := range batch {
		if row.Resource == "user" {
			c, ok := clients[row.OwnerID]
			if !ok || c.CreatedAt != row.OwnerCreated {
				continue
			}
			row.Tag = c.Name
		}
		current = append(current, row)
	}
	return current, clients, nil
}

// Each local save is serialised with starts and restarts. The transaction
// owns the new mapping until finishSave has verified the commit.
type localOwnerChange struct {
	tracker         *core.SessionTracker
	runtimeModified bool
	previous, next  core.TrafficOwners
}

func (c *localOwnerChange) modified() {
	if c != nil {
		c.runtimeModified = true
	}
}

func (c *localOwnerChange) stage(tx *gorm.DB) error {
	if c == nil || corePtr == nil {
		return nil
	}
	box := corePtr.GetInstance()
	if box == nil {
		return nil
	}
	owners, err := localTrafficOwners(tx)
	if err != nil {
		return err
	}
	c.tracker = box.SessionTracker()
	c.next = owners
	c.previous = c.tracker.StageTrafficOwners(owners)
	return nil
}

func (c *localOwnerChange) finish(committed bool) {
	if c.tracker == nil {
		return
	}
	owners := c.previous
	if committed {
		owners = c.next
	}
	c.tracker.SetTrafficOwners(owners)
}
