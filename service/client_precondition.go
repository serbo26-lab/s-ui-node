package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"

	ipcontrol "github.com/alireza0/s-ui/antiabuse/panel"
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodes"
	"gorm.io/gorm"
)

var ErrClientRevision = errors.New("client revision does not match")

type ClientSaveView struct {
	Client   model.Client `json:"client"`
	Revision string       `json:"revision"`
}

type clientPrecondition struct {
	id       uint
	revision string
}

func readClientSaveView(tx *gorm.DB, id uint) (ClientSaveView, error) {
	var result ClientSaveView
	rows := make([]model.Client, 1)
	if err := tx.First(&rows[0], id).Error; err != nil {
		return result, err
	}
	if err := nodes.HydrateClientAssignments(tx, rows); err != nil {
		return result, err
	}
	if err := ipcontrol.HydrateClientPolicies(tx, rows); err != nil {
		return result, err
	}
	client := rows[0]
	encoded, err := json.Marshal(client)
	if err != nil {
		return result, err
	}
	prefix := strconv.FormatUint(client.NodeGeneration, 10) + "\n"
	stamp := sha256.Sum256(append([]byte(prefix), encoded...))
	return ClientSaveView{Client: client, Revision: hex.EncodeToString(stamp[:])}, nil
}

func (s *ConfigService) ReadClientForSave(id uint) (ClientSaveView, error) {
	if id == 0 {
		return ClientSaveView{}, ErrClientRevision
	}
	var result ClientSaveView
	err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		var err error
		result, err = readClientSaveView(tx, id)
		return err
	})
	return result, err
}

func (s *ConfigService) SaveClientIfCurrent(id uint, revision, action string, data json.RawMessage, actor, hostname string) ([]string, error) {
	decoded, err := hex.DecodeString(revision)
	if id == 0 || err != nil || len(decoded) != sha256.Size {
		return nil, ErrClientRevision
	}
	request := configSave{object: "clients", action: action, data: data, actor: actor, hostname: hostname}
	return s.save(request, &clientPrecondition{id, revision})
}

func (c clientPrecondition) prepare(tx *gorm.DB, action string, data json.RawMessage) (string, json.RawMessage, error) {
	current, err := readClientSaveView(tx, c.id)
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && current.Revision != c.revision) {
		return "", nil, ErrClientRevision
	}
	if err != nil {
		return "", nil, err
	}
	switch action {
	case "del":
		key, err := json.Marshal(c.id)
		return action, key, err
	case "editbulk":
		var clients []struct {
			ID uint `json:"id"`
		}
		if err := json.Unmarshal(data, &clients); err != nil || len(clients) != 1 || clients[0].ID != c.id {
			return "", nil, ErrClientRevision
		}
		return action, data, nil
	case "links":
		var links []map[string]string
		if err := json.Unmarshal(data, &links); err != nil || links == nil {
			return "", nil, errors.New("invalid links")
		}
		current.Client.Links = data
		body, err := json.Marshal(current.Client)
		return "edit", body, err
	default:
		return "", nil, errors.New("unsupported client action")
	}
}
