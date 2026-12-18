package service

import (
	ipcontrol "github.com/alireza0/s-ui/antiabuse/panel"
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

func prepareClientIdentity(tx *gorm.DB, client *model.Client) error {
	if err := setConfigIdentity(client); err != nil {
		return err
	}
	return nodes.PrepareClientCredentials(tx, client)
}

func (s *ClientService) prepareClientInboundUpdates(tx *gorm.DB, client *model.Client) ([]uint, error) {
	if err := prepareClientIdentity(tx, client); err != nil {
		return nil, err
	}
	return s.findInboundsChanges(tx, client, false)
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
	return ipcontrol.DeleteClientPolicies(tx, ids)
}
