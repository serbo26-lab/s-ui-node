package service

import (
	"encoding/json"
	"errors"
	"slices"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodeagent"
	"github.com/alireza0/s-ui/nodes"
	"gorm.io/gorm"
)

// LocalCredentialTypes lists protocols for which native client keys can be created.
func LocalCredentialTypes() []string {
	return slices.DeleteFunc(nodeagent.InboundTypes(true), nodeagent.ProxyInbound)
}

func prepareLocalAccess(tx *gorm.DB, client *model.Client) error {
	var ids []uint
	if err := json.Unmarshal(client.Inbounds, &ids); err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	var kinds []string
	if err := tx.Model(&model.Inbound{}).Where("id IN ? AND enable = ? AND type IN ?", ids, true, LocalCredentialTypes()).Pluck("type", &kinds).Error; err != nil {
		return err
	}
	if len(kinds) != len(ids) {
		return errors.New("invalid, duplicate or inactive local inbound")
	}
	return nodes.EnsureLocalCredentials(client, kinds)
}
