package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

var ErrClientRevision = errors.New("client revision does not match")

type ClientSaveView struct {
	Client       model.Client `json:"client"`
	Revision     string       `json:"revision"`
	PauseVersion string       `json:"pauseVersion,omitempty"`
	QuotaPaused  bool         `json:"quotaPaused,omitempty"`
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
	if err := hydrateClientExtensions(tx, rows); err != nil {
		return result, err
	}
	client := rows[0]
	client.UsageCycleOpen = usageCycleOpen(&client, time.Now().Unix())
	encoded, err := json.Marshal(client)
	if err != nil {
		return result, err
	}
	prefix := strconv.FormatUint(client.NodeGeneration, 10) + "\n"
	if client.UsageStartNS != 0 {
		prefix += "period=" + strconv.FormatInt(client.UsageStartNS, 10) + "\n"
	}
	if client.QuotaPaused {
		prefix += "quota\n"
	}
	if client.NodeAssignmentRevision != 0 {
		prefix += "assignments=" + strconv.FormatUint(client.NodeAssignmentRevision, 10) + "\n"
	}
	stamp := sha256.Sum256(append([]byte(prefix), encoded...))
	result = ClientSaveView{Client: client, Revision: hex.EncodeToString(stamp[:])}
	if !client.Enable {
		result.PauseVersion = strconv.FormatUint(client.NodeGeneration, 10)
		result.QuotaPaused = client.QuotaPaused
	}
	return result, nil
}

func (s *ConfigService) ReadClientForSave(id uint) (ClientSaveView, error) {
	if id == 0 {
		return ClientSaveView{}, ErrClientRevision
	}
	var result ClientSaveView
	err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		var err error
		result, err = readClientSaveView(tx, id)
		if err != nil {
			return err
		}
		// Hydrate observations only after computing the revision. A subscription
		// refresh must not invalidate an otherwise current write precondition.
		clients := []model.Client{result.Client}
		hydrateClientFetches(tx, clients)
		result.Client = clients[0]
		return nil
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

func (s *ClientService) saveIfCurrent(tx *gorm.DB, c clientPrecondition, request *configSave) ([]uint, error) {
	current, err := readClientSaveView(tx, c.id)
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && current.Revision != c.revision) {
		return nil, ErrClientRevision
	}
	if err != nil {
		return nil, err
	}
	switch request.action {
	case "del":
		request.data = json.RawMessage(strconv.FormatUint(uint64(c.id), 10))
	case "editbulk":
		var clients []struct {
			ID uint `json:"id"`
		}
		if err := json.Unmarshal(request.data, &clients); err != nil || len(clients) != 1 || clients[0].ID != c.id {
			return nil, ErrClientRevision
		}
	case "links":
		return nil, s.replaceClientLinks(tx, &current.Client, request)
	default:
		return nil, errors.New("unsupported client action")
	}
	return s.Save(tx, request.action, request.data, request.hostname)
}

// Link edits share the ordinary local-link generator. A full client edit
// would also rewrite imported identities and reapply unrelated assignments.
func (s *ClientService) replaceClientLinks(tx *gorm.DB, client *model.Client, request *configSave) error {
	var links []map[string]string
	if err := json.Unmarshal(request.data, &links); err != nil || links == nil {
		return errors.New("invalid links")
	}
	for _, link := range links {
		if link == nil {
			return errors.New("invalid link")
		}
	}
	client.Links = request.data
	if err := s.updateLinksWithFixedInbounds(tx, []*model.Client{client}, request.hostname); err != nil {
		return err
	}
	if err := tx.Model(client).Update("links", client.Links).Error; err != nil {
		return err
	}
	// Keep the changes log scoped to this operation.
	request.action = "edit"
	data, err := json.Marshal(struct {
		ID    uint            `json:"id"`
		Links json.RawMessage `json:"links"`
	}{client.Id, client.Links})
	request.data = data
	return err
}
