package service

import (
	"time"

	ipcontrol "github.com/alireza0/s-ui/antiabuse/panel"
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodes"
	"github.com/alireza0/s-ui/warp"
	"gorm.io/gorm"
)

// The list, editor and conditional revision must agree on every assignment.
func hydrateClientExtensions(db *gorm.DB, clients []model.Client) error {
	if err := nodes.HydrateClientAssignments(db, clients); err != nil {
		return err
	}
	if err := warp.Hydrate(db, clients); err != nil {
		return err
	}
	return ipcontrol.HydrateClientPolicies(db, clients)
}

func prepareClientIdentity(tx *gorm.DB, client, previous *model.Client) error {
	if previous != nil && !previous.Enable && previous.Expiry > 0 && previous.Expiry <= time.Now().Unix() {
		if err := warp.QueueExpired(tx, time.Now().Unix(), previous.Id); err != nil {
			return err
		}
	}
	if client.EnsureLocalCredentials {
		if err := prepareLocalAccess(tx, client); err != nil {
			return err
		}
	}
	if err := setConfigIdentity(client, previous); err != nil {
		return err
	}
	if err := nodes.PrepareClientCredentials(tx, client); err != nil {
		return err
	}
	// The node path advances this generation when effective access changes.
	// A local-only card or an already disabled card needs the same protection
	// against a later explicit disable, even when its visible fields match.
	if previous != nil && client.ExplicitDisable && client.NodeGeneration == previous.NodeGeneration {
		client.NodeGeneration++
	}
	return nil
}

func saveClientExtensions(tx *gorm.DB, clients ...*model.Client) error {
	for _, client := range clients {
		if err := nodes.SaveClientAssignments(tx, client); err != nil {
			return err
		}
		if err := warp.SaveAssignments(tx, client); err != nil {
			return err
		}
		if err := ipcontrol.SaveClientPolicy(tx, client.Id, client.CreatedAt, client.IPControl); err != nil {
			return err
		}
	}
	return nil
}

func deleteClientExtensions(tx *gorm.DB, ids []uint) error {
	if err := nodes.DeleteClientAssignments(tx, ids); err != nil {
		return err
	}
	if err := warp.DeleteClients(tx, ids); err != nil {
		return err
	}
	if err := ipcontrol.DeleteClientPolicies(tx, ids); err != nil {
		return err
	}
	if err := tx.Where("client_id IN ?", ids).Delete(&model.PersonalWGProfile{}).Error; err != nil {
		return err
	}
	return database.DeleteSubscriptionFetches(tx, ids)
}
