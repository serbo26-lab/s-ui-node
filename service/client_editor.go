package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

// EditorClient is returned only to the cookie-authenticated panel.
// The token API has a separate, stricter revision that includes traffic.
type EditorClient struct {
	model.Client
	EditRevision string `json:"editRevision"`
}

// Counter updates do not invalidate a client's edit revision or the panel config.
type ClientCounters struct {
	ID        uint  `json:"id"`
	CreatedAt int64 `json:"createdAt"`
	Up        int64 `json:"up"`
	Down      int64 `json:"down"`
	OnlineAt  int64 `json:"onlineAt"`
}

func (s *ClientService) EditorCounters() ([]ClientCounters, error) {
	var rows []ClientCounters
	err := database.GetDB().Model(&model.Client{}).
		Select("id, created_at, up, down, online_at").Scan(&rows).Error
	return rows, err
}

func editorRevision(c model.Client) (string, error) {
	// Usage and the applied listener projection can change during an edit.
	// Keep the editable assignments, the access generation, and all stored
	// credentials and links in the comparison, even on the compact list.
	c.Up, c.Down, c.TotalUp, c.TotalDown, c.OnlineAt = 0, 0, 0, 0, 0
	c.NodeInbounds = nil
	encoded, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	h.Write([]byte("editor\n" + strconv.FormatUint(c.NodeGeneration, 10) + "\n"))
	if c.UsageStartNS != 0 {
		h.Write([]byte("period=" + strconv.FormatInt(c.UsageStartNS, 10) + "\n"))
	}
	if c.QuotaPaused {
		h.Write([]byte("quota\n"))
	}
	if c.NodeAssignmentRevision != 0 {
		h.Write([]byte("assignments=" + strconv.FormatUint(c.NodeAssignmentRevision, 10) + "\n"))
	}
	h.Write(encoded)
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Load the assignments and their owner from one snapshot. Bound the number
// of credentials retained while computing stamps for a large compact list.
func visitEditorClients(tx, query *gorm.DB, visit func(model.Client, string) error) error {
	var batch []model.Client
	return query.FindInBatches(&batch, 250, func(_ *gorm.DB, _ int) error {
		if err := hydrateClientExtensions(tx, batch); err != nil {
			return err
		}
		for _, client := range batch {
			revision, err := editorRevision(client)
			if err != nil {
				return err
			}
			if err := visit(client, revision); err != nil {
				return err
			}
		}
		return nil
	}).Error
}

func (s *ClientService) EditorClients(id string) ([]EditorClient, error) {
	result := make([]EditorClient, 0)
	err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		query := tx
		if id != "" {
			query = tx.Where("id IN ?", strings.Split(id, ","))
		}
		return visitEditorClients(tx, query, func(c model.Client, revision string) error {
			if id == "" {
				c.Config, c.Links = nil, nil
				c.TotalUp, c.TotalDown = 0, 0
			}
			result = append(result, EditorClient{Client: c, EditRevision: revision})
			return nil
		})
	})
	return result, err
}

func (s *ConfigService) SaveEditorClients(action string, data json.RawMessage, base, actor, hostname string) ([]string, error) {
	var versions map[uint]string
	if err := json.Unmarshal([]byte(base), &versions); err != nil || len(versions) == 0 {
		return nil, ErrClientRevision
	}
	return s.save(configSave{
		object: "clients", action: action, data: data, actor: actor, hostname: hostname, clientBase: versions,
	}, nil)
}

func editorTargets(action string, data json.RawMessage) ([]uint, error) {
	var ids []uint
	switch action {
	case "edit", "editbulk":
		if action == "edit" {
			data = append(append([]byte{'['}, data...), ']')
		}
		var rows []struct {
			ID uint `json:"id"`
		}
		if err := json.Unmarshal(data, &rows); err != nil {
			return nil, err
		}
		for _, row := range rows {
			ids = append(ids, row.ID)
		}
	case "del", "delbulk":
		if action == "del" {
			data = append(append([]byte{'['}, data...), ']')
		}
		if err := json.Unmarshal(data, &ids); err != nil {
			return nil, err
		}
	default:
		return nil, ErrClientRevision
	}
	return ids, nil
}

// Check the complete target set in the write transaction, before the first
// mutation. A missing, extra, duplicate or stale row rejects the entire batch.
func (r configSave) checkEditorClients(tx *gorm.DB) error {
	ids, err := editorTargets(r.action, r.data)
	if err != nil || len(ids) != len(r.clientBase) {
		return ErrClientRevision
	}
	for _, id := range ids {
		if id == 0 || r.clientBase[id] == "" {
			return ErrClientRevision
		}
	}
	count := 0
	err = visitEditorClients(tx, tx.Where("id IN ?", ids), func(c model.Client, revision string) error {
		if r.clientBase[c.Id] != revision {
			return ErrClientRevision
		}
		count++
		return nil
	})
	if err != nil {
		return err
	}
	if count != len(ids) {
		return ErrClientRevision
	}
	return nil
}
