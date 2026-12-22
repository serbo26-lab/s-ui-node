package service

import (
	"encoding/json"
	"slices"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/util/common"
	"gorm.io/gorm"
)

func (s *ClientService) editBulk(tx *gorm.DB, data json.RawMessage, hostname string) ([]uint, error) {
	var rows []json.RawMessage
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(rows))
	seenIDs := make(map[uint]bool, len(rows))
	clients := make([]*model.Client, 0, len(rows))
	var relink []*model.Client
	var inboundIDs []uint
	for _, row := range rows {
		client, changed, refresh, err := s.prepareBulkEdit(tx, row)
		if err != nil {
			return nil, err
		}
		if seen[client.Name] {
			return nil, common.NewErrorf("duplicate client name %q in request", client.Name)
		}
		if seenIDs[client.Id] {
			return nil, common.NewError("duplicate client ID in request")
		}
		seen[client.Name] = true
		seenIDs[client.Id] = true
		clients = append(clients, client)
		inboundIDs = common.UnionUintArray(inboundIDs, changed)
		if refresh {
			relink = append(relink, client)
		}
	}
	if len(relink) > 0 {
		if err := s.updateLinksWithFixedInbounds(tx, relink, hostname); err != nil {
			return nil, err
		}
	}
	for chunk := range slices.Chunk(clients, clientSaveBatch) {
		if err := tx.Save(chunk).Error; err != nil {
			return nil, err
		}
	}
	return inboundIDs, saveClientExtensions(tx, clients...)
}

func (s *ClientService) prepareBulkEdit(tx *gorm.DB, row json.RawMessage) (*model.Client, []uint, bool, error) {
	var key struct {
		ID              uint   `json:"id"`
		Enable          *bool  `json:"enable"`
		Up              *int64 `json:"up"`
		Down            *int64 `json:"down"`
		CreatedAt       *int64 `json:"createdAt"`
		PreserveTraffic *bool  `json:"preserveTraffic"`
		ScheduledReset  *int64 `json:"scheduledReset"`
	}
	if err := json.Unmarshal(row, &key); err != nil || key.ID == 0 {
		return nil, nil, false, common.NewError("invalid bulk client ID")
	}
	var previous model.Client
	if err := tx.First(&previous, key.ID).Error; err != nil {
		return nil, nil, false, err
	}
	// Older list forms omit some stored fields. Decode onto the current
	// values, keeping the previous RawMessage slices separate for comparison.
	client := previous
	client.Config, client.Links, client.Inbounds = nil, nil, nil
	if err := json.Unmarshal(row, &client); err != nil {
		return nil, nil, false, err
	}
	// Legacy list projections omit the client config and links. Such a row
	// can still show zero usage and no expiry after the scheduler has run.
	// Explicit reset requests (including compact API patches) stay distinct.
	if key.CreatedAt != nil && key.PreserveTraffic == nil && key.ScheduledReset == nil && client.Config == nil && client.Links == nil {
		client.PreserveTraffic = true
		if client.Expiry == 0 {
			client.Expiry = previous.Expiry
		}
		client.DelayStart, client.NextReset = previous.DelayStart, previous.NextReset
	}
	client.Config, client.Links = previous.Config, previous.Links
	if client.Inbounds == nil {
		client.Inbounds = previous.Inbounds
	}
	if err := s.validateClient(tx, &client); err != nil {
		return nil, nil, false, err
	}
	// A patch with no counters must not reset an apparently idle card.
	if key.Up == nil && key.Down == nil {
		client.PreserveTraffic = true
	}
	if key.ScheduledReset != nil {
		if key.Up == nil || key.Down == nil || !resetsUsage(&client) || !advanceUsageSchedule(&client, &previous, *key.ScheduledReset) {
			return nil, nil, false, ErrClientRevision
		}
	}
	restoreServerOwnedFields(&client, &previous)
	if key.Enable != nil {
		client.ExplicitDisable = !client.Enable
		client.QuotaPaused = false
	}
	if err := prepareClientIdentity(tx, &client, &previous); err != nil {
		return nil, nil, false, err
	}
	ids, relink, err := clientInboundChanges(&previous, &client)
	return &client, ids, relink, err
}
