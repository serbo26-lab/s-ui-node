package service

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/logger"
	"github.com/alireza0/s-ui/nodes"
	"github.com/alireza0/s-ui/util"
	"github.com/alireza0/s-ui/util/common"
	"github.com/alireza0/s-ui/warp"

	"gorm.io/gorm"
)

type ClientService struct{}

func (s *ClientService) Get(id string) (*[]model.Client, error) {
	if id == "" {
		return s.GetAll()
	}
	return s.getById(id)
}

func (s *ClientService) getById(id string) (*[]model.Client, error) {
	db := database.GetDB()
	client := make([]model.Client, 0)
	err := db.Model(model.Client{}).Where("id in ?", strings.Split(id, ",")).Scan(&client).Error
	if err != nil {
		return nil, err
	}
	if err := hydrateClientExtensions(db, client); err != nil {
		return nil, err
	}
	hydrateClientFetches(db, client)

	now := time.Now().Unix()
	for i := range client {
		client[i].UsageCycleOpen = usageCycleOpen(&client[i], now)
	}
	return &client, nil
}

// Delivery timestamps are observations, not required for reading or editing a client.
func hydrateClientFetches(db *gorm.DB, clients []model.Client) {
	if err := database.HydrateSubscriptionFetches(db, clients); err != nil {
		logger.Warning("subscription fetch history unavailable")
	}
}

func (s *ClientService) GetAll() (*[]model.Client, error) {
	db := database.GetDB()
	clients := make([]model.Client, 0)
	err := db.Model(model.Client{}).
		Select("`id`, `enable`, `name`, `desc`, `group`, `remark`, `inbounds`, `up`, `down`, `volume`, `expiry`, `created_at`, `online_at`, `delay_start`, `auto_reset`, `reset_days`, `next_reset`").
		Scan(&clients).Error
	if err != nil {
		return nil, err
	}
	if err := hydrateClientExtensions(db, clients); err != nil {
		return nil, err
	}
	return &clients, nil
}

// validateClient rejects negative usage, empty names and duplicate names,
// then stores the trimmed name back on the client.
func (s *ClientService) validateClient(tx *gorm.DB, client *model.Client) error {
	if client.Volume < 0 || client.Up < 0 || client.Down < 0 || client.TotalUp < 0 || client.TotalDown < 0 {
		return common.NewError("client volume and traffic must be nonnegative")
	}
	name := strings.TrimSpace(client.Name)
	if name == "" {
		return common.NewError("client name must not be empty")
	}
	query := tx.Model(model.Client{}).Where("name = ?", name)
	if client.Id != 0 {
		query = query.Where("id != ?", client.Id)
	}
	var count int64
	if err := query.Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return common.NewErrorf("client name %q is already in use", name)
	}
	if client.Id != 0 {
		// The core knows a client's connections by this name: it is their auth_user.
		var oldName string
		err := tx.Model(model.Client{}).Select("name").Where(whereID, client.Id).Find(&oldName).Error
		if err != nil {
			return err
		}
		if err = checkRuleSelectors(tx, "client", "auth_user", oldName, name); err != nil {
			return err
		}
	}
	client.Name = name
	return nil
}

// A caller-supplied ID could reproduce a deleted account's traffic key
// (ID + second of creation). Only SQLite allocates IDs for API creations.
// The separate raw check distinguishes an omitted ID from JSON null.
func checkClientCreateIDs(data json.RawMessage, bulk bool) error {
	type row struct {
		ID json.RawMessage `json:"id"`
	}
	var entries []*row
	if bulk {
		if err := json.Unmarshal(data, &entries); err != nil {
			return err
		}
	} else {
		var entry *row
		if err := json.Unmarshal(data, &entry); err != nil {
			return err
		}
		entries = []*row{entry}
	}
	if len(entries) == 0 {
		return common.NewError("empty client list")
	}
	for _, entry := range entries {
		if entry == nil || len(entry.ID) != 0 && string(entry.ID) != "0" {
			return common.NewError("omit client ID or use zero when creating a client")
		}
	}
	return nil
}

func (s *ClientService) Save(tx *gorm.DB, act string, data json.RawMessage, hostname string) ([]uint, error) {
	return s.saveClients(tx, &configSave{action: act, data: data, hostname: hostname})
}

func (s *ClientService) saveClients(tx *gorm.DB, request *configSave) ([]uint, error) {
	act, data, hostname := request.action, request.data, request.hostname
	var err error
	var inboundIds []uint
	if act == "new" || act == "addbulk" {
		if err = checkClientCreateIDs(data, act == "addbulk"); err != nil {
			return nil, err
		}
	}

	switch act {
	case "new", "edit":
		return s.saveClientCard(tx, request)
	case "addbulk":
		var clients []*model.Client
		err = json.Unmarshal(data, &clients)
		if err != nil {
			return nil, err
		}
		now := time.Now().Unix()
		// Every client is validated before any of them is written, so the
		// batch has to be checked against itself as well as against the table.
		seen := make(map[string]bool, len(clients))
		for _, client := range clients {
			if client == nil {
				return nil, common.NewError("invalid bulk client")
			}
			if err = s.validateClient(tx, client); err != nil {
				return nil, err
			}
			if seen[client.Name] {
				return nil, common.NewErrorf("duplicate client name %q in request", client.Name)
			}
			seen[client.Name] = true
			if err = prepareClientIdentity(tx, client, nil); err != nil {
				return nil, err
			}
			client.CreatedAt = now
			var ids []uint
			if err = json.Unmarshal(client.Inbounds, &ids); err != nil {
				return nil, err
			}
			inboundIds = common.UnionUintArray(inboundIds, ids)
		}
		err = s.updateLinksWithFixedInbounds(tx, clients, hostname)
		if err != nil {
			return nil, err
		}
		err = tx.CreateInBatches(clients, clientSaveBatch).Error
		if err != nil {
			return nil, err
		}
		if err = saveClientExtensions(tx, clients...); err != nil {
			return nil, err
		}
	case "editbulk":
		return s.editBulk(tx, data, hostname)
	case "delbulk":
		var ids []uint
		err = json.Unmarshal(data, &ids)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			var client model.Client
			err = tx.Where(whereID, id).First(&client).Error
			if err != nil {
				return nil, err
			}
			var clientInbounds []uint
			err = json.Unmarshal(client.Inbounds, &clientInbounds)
			if err != nil {
				return nil, err
			}
			inboundIds = common.UnionUintArray(inboundIds, clientInbounds)
		}
		if err = deleteClientExtensions(tx, ids); err != nil {
			return nil, err
		}
		err = tx.Where("id in ?", ids).Delete(model.Client{}).Error
		if err != nil {
			return nil, err
		}

	case "del":
		var id uint
		err = json.Unmarshal(data, &id)
		if err != nil {
			return nil, err
		}
		var client model.Client
		err = tx.Where(whereID, id).First(&client).Error
		if err != nil {
			return nil, err
		}
		err = json.Unmarshal(client.Inbounds, &inboundIds)
		if err != nil {
			return nil, err
		}
		if err = deleteClientExtensions(tx, []uint{id}); err != nil {
			return nil, err
		}
		err = tx.Where(whereID, id).Delete(model.Client{}).Error
		if err != nil {
			return nil, err
		}

	default:
		return nil, common.NewErrorf("unknown action: %s", act)
	}

	return inboundIds, nil
}

func (s *ClientService) saveClientCard(tx *gorm.DB, request *configSave) ([]uint, error) {
	var client model.Client
	if err := json.Unmarshal(request.data, &client); err != nil {
		return nil, err
	}
	if err := s.validateClient(tx, &client); err != nil {
		return nil, err
	}
	var previous *model.Client
	var err error
	if request.action == "edit" {
		previous, err = loadClientForEdit(tx, &client, request)
		if err != nil {
			return nil, err
		}
		// Compare permissions only after reconciling the current counters.
		if err := s.preserveServerOwnedFields(tx, &client); err != nil {
			return nil, err
		}
	}
	if err = prepareClientIdentity(tx, &client, previous); err != nil {
		return nil, err
	}
	if err := s.updateLinksWithFixedInbounds(tx, []*model.Client{&client}, request.hostname); err != nil {
		return nil, err
	}
	var inboundIds []uint
	if previous == nil {
		client.CreatedAt = time.Now().Unix()
		if err := json.Unmarshal(client.Inbounds, &inboundIds); err != nil {
			return nil, err
		}
		err = tx.Create(&client).Error
	} else {
		inboundIds, _, err = clientInboundChanges(previous, &client)
		if err != nil {
			return nil, err
		}
		err = tx.Save(&client).Error
	}
	if err != nil {
		return nil, err
	}
	if err := saveClientExtensions(tx, &client); err != nil {
		return nil, err
	}
	return inboundIds, nil
}

// preserveServerOwnedFields restores the columns the panel maintains itself.
// The traffic counters matter as much as the timestamps: the stats job writes
// up/down every ten seconds, so a stale form would roll them back.
func (s *ClientService) preserveServerOwnedFields(tx *gorm.DB, client *model.Client) error {
	var existing model.Client
	if err := tx.Model(model.Client{}).
		Select("created_at", "online_at", "up", "down", "total_up", "total_down", "usage_start_ns").
		Where(whereID, client.Id).First(&existing).Error; err != nil {
		return err
	}
	restoreServerOwnedFields(client, &existing)
	return nil
}

func resetsUsage(client *model.Client) bool {
	return !client.PreserveTraffic && client.Up == 0 && client.Down == 0
}

func restoreServerOwnedFields(client, existing *model.Client) {
	client.CreatedAt = existing.CreatedAt
	client.OnlineAt = existing.OnlineAt
	client.UsageStartNS = existing.UsageStartNS

	// Older callers and explicit resets retain the native zero-pair convention.
	if resetsUsage(client) {
		client.UsageStartNS = time.Now().UnixNano()
		client.TotalUp = model.AddTraffic(existing.TotalUp, existing.Up)
		client.TotalDown = model.AddTraffic(existing.TotalDown, existing.Down)
		return
	}

	client.Up = existing.Up
	client.Down = existing.Down
	client.TotalUp = existing.TotalUp
	client.TotalDown = existing.TotalDown
}

func linkRemark(prefix bool, remark string) string {
	if !prefix {
		return ""
	}
	return remark
}

func clientNameJSON(name string) json.RawMessage {
	encoded, err := json.Marshal(name)
	if err != nil {
		// json.Marshal of a string cannot fail, but never emit broken JSON.
		return json.RawMessage(`""`)
	}
	return json.RawMessage(encoded)
}

func (s *ClientService) updateLinksWithFixedInbounds(tx *gorm.DB, clients []*model.Client, hostname string) error {
	remarkPrefix := (&SettingService{}).SubRemarkPrefix(tx)
	clientInboundIds := make([][]uint, len(clients))
	var allIds []uint
	for i, client := range clients {
		var ids []uint
		if err := json.Unmarshal(client.Inbounds, &ids); err != nil {
			return err
		}
		clientInboundIds[i] = ids
		allIds = common.UnionUintArray(allIds, ids)
	}

	// Zero inbounds means removing local links only
	var inbounds []model.Inbound
	if len(allIds) > 0 {
		err := tx.Model(model.Inbound{}).Preload("Tls").Where("id in ? and type in ?", allIds, util.InboundTypeWithLink).Find(&inbounds).Error
		if err != nil {
			return err
		}
	}
	inboundById := make(map[uint]*model.Inbound, len(inbounds))
	for i := range inbounds {
		inboundById[inbounds[i].Id] = &inbounds[i]
	}

	for index, client := range clients {
		clientLinks, err := decodeClientLinks(client.Links)
		if err != nil {
			return err
		}

		newClientLinks := []map[string]string{}
		for _, id := range clientInboundIds[index] {
			inbound, ok := inboundById[id]
			if !ok {
				continue
			}
			newLinks := util.LinkGenerator(client.Config, inbound, hostname, linkRemark(remarkPrefix, client.Remark))
			if client.EnsureLocalCredentials && len(newLinks) == 0 {
				return common.NewError("local inbound produced no subscription link")
			}
			for _, newLink := range newLinks {
				newClientLinks = append(newClientLinks, map[string]string{
					"remark": inbound.Tag,
					"type":   "local",
					"uri":    newLink,
				})
			}
		}

		// Add non local links
		for _, clientLink := range clientLinks {
			if clientLink["type"] != "local" {
				newClientLinks = append(newClientLinks, clientLink)
			}
		}

		links, err := json.MarshalIndent(newClientLinks, "", "  ")
		if err != nil {
			return err
		}
		clients[index].Links = links
	}
	return nil
}

func (s *ClientService) UpdateClientsOnInboundAdd(tx *gorm.DB, initIds string, inboundId uint, hostname string) error {
	remarkPrefix := (&SettingService{}).SubRemarkPrefix(tx)
	clientIds := strings.Split(initIds, ",")
	var clients []model.Client
	err := tx.Model(model.Client{}).Where("id in ?", clientIds).Find(&clients).Error
	if err != nil {
		return err
	}
	var inbound model.Inbound
	err = tx.Model(model.Inbound{}).Preload("Tls").Where(whereID, inboundId).Find(&inbound).Error
	if err != nil {
		return err
	}
	for _, client := range clients {
		// Add inbounds
		var clientInbounds []uint
		if err := json.Unmarshal(client.Inbounds, &clientInbounds); err != nil {
			return err
		}
		clientInbounds = append(clientInbounds, inboundId)
		client.Inbounds, err = json.MarshalIndent(clientInbounds, "", "  ")
		if err != nil {
			return err
		}
		if err := updateInboundLinks(&client, &inbound, hostname, "", remarkPrefix); err != nil {
			return err
		}
		err = tx.Save(&client).Error
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *ClientService) UpdateClientsOnInboundDelete(tx *gorm.DB, id uint, tag string) error {
	var clientIds []uint
	err := tx.Raw("SELECT clients.id FROM clients, json_each(CAST(clients.inbounds AS TEXT)) AS je WHERE je.value = ?", id).Scan(&clientIds).Error
	if err != nil {
		return err
	}
	if len(clientIds) == 0 {
		return nil
	}
	var clients []model.Client
	err = tx.Model(model.Client{}).Where(whereClientIDs, clientIds).Find(&clients).Error
	if err != nil {
		return err
	}
	for _, client := range clients {
		var ids []uint
		if err := json.Unmarshal(client.Inbounds, &ids); err != nil {
			return err
		}
		client.Inbounds, err = json.MarshalIndent(slices.DeleteFunc(ids, func(value uint) bool { return value == id }), "", "  ")
		if err != nil {
			return err
		}
		if err := updateInboundLinks(&client, nil, "", tag, false); err != nil {
			return err
		}
		err = tx.Save(&client).Error
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *ClientService) UpdateLinksByInboundChange(tx *gorm.DB, inbounds *[]model.Inbound, hostname string, oldTag string) error {
	remarkPrefix := (&SettingService{}).SubRemarkPrefix(tx)
	var err error
	for _, inbound := range *inbounds {
		var clientIds []uint
		err = tx.Raw("SELECT clients.id FROM clients, json_each(CAST(clients.inbounds AS TEXT)) AS je WHERE je.value = ?", inbound.Id).Scan(&clientIds).Error
		if err != nil {
			return err
		}
		if len(clientIds) == 0 {
			continue
		}
		var clients []model.Client
		err = tx.Model(model.Client{}).Where(whereClientIDs, clientIds).Find(&clients).Error
		if err != nil {
			return err
		}
		for _, client := range clients {
			if err := updateInboundLinks(&client, &inbound, hostname, oldTag, remarkPrefix); err != nil {
				return err
			}
			err = tx.Save(&client).Error
			if err != nil {
				return err
			}
		}
	}
	return nil
}

const (
	clientSaveBatch    = 500
	changesInsertBatch = 1000
)

// HasDepletedClients is a read-only hint. DepleteClients checks again in its
// transaction after applying any scheduled counter resets.
func (s *ClientService) HasDepletedClients(now int64) (bool, error) {
	var due bool
	err := database.GetDB().Raw("SELECT EXISTS (SELECT 1 FROM clients WHERE enable = true AND "+model.ClientDepletedSQL+")", now).Scan(&due).Error
	return due, err
}

const periodicResetDue = "delay_start = false AND auto_reset = true AND reset_days > 0 AND next_reset < ?"

func (s *ClientService) DepleteClients() ([]uint, error) {
	lifecycleMu.Lock()
	defer lifecycleMu.Unlock()
	db := database.GetDB()
	var inboundIds []uint
	var changed bool
	dt := time.Now().Unix()
	var due bool
	if err := db.Raw("SELECT EXISTS (SELECT 1 FROM clients WHERE "+periodicResetDue+")", dt).Scan(&due).Error; err != nil {
		return nil, err
	}
	if due {
		if err := flushLocalUsage(); err != nil {
			return nil, err
		}
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		var err error
		inboundIds, err = s.depleteClients(tx, dt, &changed)
		return err
	})
	if err != nil {
		return nil, err
	}
	if changed {
		database.NotifyNodeTasks()
		warp.Notify()
		MarkChanged(dt)
	}
	// Leave busy pages to the regular checkpoint instead of delaying revocation.
	if err := db.Exec("PRAGMA wal_checkpoint(PASSIVE)").Error; err != nil {
		logger.Error("Error checkpointing WAL: ", err.Error())
	}
	return inboundIds, nil
}

func (s *ClientService) depleteClients(tx *gorm.DB, dt int64, changed *bool) ([]uint, error) {
	var clients []model.Client
	var changes []model.Changes
	inboundIds, err := s.resetClients(tx, dt, changed)
	if err != nil {
		return nil, err
	}

	// Deplete clients
	err = tx.Model(model.Client{}).Where("enable = true AND "+model.ClientDepletedSQL, dt).Scan(&clients).Error
	if err != nil {
		return nil, err
	}

	for _, client := range clients {
		var userInbounds []uint
		json.Unmarshal(client.Inbounds, &userInbounds)
		// Find changed inbounds
		inboundIds = common.UnionUintArray(inboundIds, userInbounds)
		changes = append(changes, model.Changes{
			DateTime: dt,
			Actor:    "DepleteJob",
			Key:      "clients",
			Action:   "disable",
			Obj:      clientNameJSON(client.Name),
		})
	}

	// Save changes
	if len(changes) > 0 {
		ids := make([]uint, 0, len(clients))
		for _, client := range clients {
			ids = append(ids, client.Id)
		}
		columns := map[string]interface{}{
			"enable":       false,
			"quota_paused": gorm.Expr("COALESCE(expiry, 0) <= 0 OR expiry > ?", dt),
		}
		if err = nodes.PrepareClientDepletion(tx, ids, columns); err != nil {
			return nil, err
		}
		err = tx.Model(model.Client{}).Where(whereClientIDs, ids).Updates(columns).Error
		if err != nil {
			return nil, err
		}
		if err = warp.QueueExpired(tx, dt, ids...); err != nil {
			return nil, err
		}
		err = recordChanges(tx, changes...)
		if err != nil {
			return nil, err
		}
		*changed = true
	}

	return inboundIds, nil
}

func (s *ClientService) ResetClients(tx *gorm.DB, dt int64) ([]uint, error) {
	var changed bool
	ids, err := s.resetClients(tx, dt, &changed)
	if err == nil && changed {
		MarkChanged(dt)
	}
	return ids, err
}

func (s *ClientService) resetClients(tx *gorm.DB, dt int64, changed *bool) ([]uint, error) {
	var err error
	var resetClients, allClients []*model.Client
	var changes []model.Changes
	var inboundIds []uint
	// Set delay start without periodic reset
	err = tx.Model(model.Client{}).
		Where("enable = true AND delay_start = true AND auto_reset = false AND " + model.ClientUsedSQL).Find(&resetClients).Error
	if err != nil {
		return nil, err
	}
	for _, client := range resetClients {
		client.Expiry = dt + (int64(client.ResetDays) * 86400)
		client.DelayStart = false
		changes = append(changes, model.Changes{
			DateTime: dt,
			Actor:    "ResetJob",
			Key:      "clients",
			Action:   "reset",
			Obj:      clientNameJSON(client.Name),
		})
	}
	allClients = append(allClients, resetClients...)

	// Set delay start with periodic reset
	err = tx.Model(model.Client{}).
		Where("enable = true AND delay_start = true AND auto_reset = true AND " + model.ClientUsedSQL).Find(&resetClients).Error
	if err != nil {
		return nil, err
	}
	for _, client := range resetClients {
		client.NextReset = dt + (int64(client.ResetDays) * 86400)
		client.DelayStart = false
		changes = append(changes, model.Changes{
			DateTime: dt,
			Actor:    "ResetJob",
			Key:      "clients",
			Action:   "reset",
			Obj:      clientNameJSON(client.Name),
		})
	}
	allClients = append(allClients, resetClients...)

	// reset_days > 0 is a backstop: at zero, NextReset becomes dt + 0 == dt, so
	// the row matches every minute and the volume quota is never reached.
	err = tx.Model(model.Client{}).
		Where(periodicResetDue, dt).Find(&resetClients).Error
	if err != nil {
		return nil, err
	}
	refresh := make(map[uint]bool)
	for _, client := range resetClients {
		// If several periods elapsed offline, only the last is still open.
		reopen := (client.Expiry <= 0 || client.Expiry > dt) && (client.QuotaPaused || client.Enable && client.QuotaReached())
		advanced := rollUsageTo(client, scheduledUsageStart(client, dt))
		// The statistics writer can already have replaced the old counters.
		// Recheck finite access that could have been filtered at the limit.
		refresh[client.Id] = !advanced && client.Volume > 0 && client.HasAccessAt(dt)
		client.NextReset = dt + (int64(client.ResetDays) * 86400)
		client.QuotaPaused = false
		changes = append(changes, model.Changes{
			DateTime: dt,
			Actor:    "ResetJob",
			Key:      "clients",
			Action:   "reset",
			Obj:      clientNameJSON(client.Name),
		})
		if reopen || refresh[client.Id] {
			client.Enable = true
			var clientInboundIds []uint
			json.Unmarshal(client.Inbounds, &clientInboundIds)
			inboundIds = common.UnionUintArray(inboundIds, clientInboundIds)
		}
	}
	allClients = append(allClients, resetClients...)

	// Save clients
	for chunk := range slices.Chunk(allClients, clientSaveBatch) {
		if err := nodes.PrepareClientResets(tx, chunk, refresh); err != nil {
			return nil, err
		}
		err = tx.Save(chunk).Error
		if err != nil {
			return nil, err
		}
	}

	// Save changes
	if len(changes) > 0 {
		err = recordChanges(tx, changes...)
		if err != nil {
			return nil, err
		}
		*changed = true
	}
	return inboundIds, nil
}

// ResetAllClientsTraffic rolls all counters into totals. Only an unexpired
// quota suspension may reopen. Refresh local and remote access for those
// accounts and for clients at the boundary before the depletion job runs.
func (s *ClientService) ResetAllClientsTraffic() ([]uint, error) {
	lifecycleMu.Lock()
	defer lifecycleMu.Unlock()
	if err := flushLocalUsage(); err != nil {
		return nil, err
	}
	db := database.GetDB()
	dt := time.Now().Unix()
	var inboundIds []uint
	var changed bool

	err := db.Transaction(func(tx *gorm.DB) error {
		const resumes = "(quota_paused OR (enable AND " + model.ClientQuotaReachedSQL + ")) AND (COALESCE(expiry, 0) <= 0 OR expiry > ?)"
		var disabled []model.Client
		if err := tx.Model(model.Client{}).Select("id", "inbounds").Where(resumes, dt).Find(&disabled).Error; err != nil {
			return err
		}
		for _, client := range disabled {
			var userInbounds []uint
			json.Unmarshal(client.Inbounds, &userInbounds)
			inboundIds = common.UnionUintArray(inboundIds, userInbounds)
		}
		ids := make([]uint, 0, len(disabled))
		for _, client := range disabled {
			ids = append(ids, client.Id)
		}
		columns := map[string]interface{}{
			"usage_start_ns":  time.Now().UnixNano(),
			"total_up":        gorm.Expr(model.ClientRollUpSQL),
			"total_down":      gorm.Expr(model.ClientRollDownSQL),
			"up":              0,
			"down":            0,
			"enable":          gorm.Expr("CASE WHEN "+resumes+" THEN 1 ELSE enable END", dt),
			"quota_paused":    false,
			"node_generation": gorm.Expr("CASE WHEN "+resumes+" THEN node_generation+1 ELSE node_generation END", dt),
		}
		if err := database.QueueClientNodeAccess(tx, ids); err != nil {
			return err
		}
		// A zero on the panel does not rule out usage on disconnected nodes.
		result := tx.Model(model.Client{}).
			Where("id > 0").
			UpdateColumns(columns)
		if result.Error != nil {
			return result.Error
		}

		if result.RowsAffected > 0 {
			if err := recordChanges(tx, model.Changes{
				DateTime: dt,
				Actor:    "ResetTrafficJob",
				Key:      "clients",
				Action:   "reset",
				Obj:      json.RawMessage("\"all\""),
			}); err != nil {
				return err
			}
			changed = true
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if changed {
		database.NotifyNodeTasks()
		MarkChanged(dt)
	}
	return inboundIds, nil
}

func loadClientForEdit(tx *gorm.DB, client *model.Client, request *configSave) (*model.Client, error) {
	if client.Id == 0 {
		return nil, common.NewError("invalid client ID")
	}
	var previous model.Client
	if err := tx.First(&previous, client.Id).Error; err != nil {
		return nil, err
	}
	if err := restoreClientPause(client, &previous, request); err != nil {
		return nil, err
	}
	if client.Inbounds == nil {
		client.Inbounds = previous.Inbounds
	}
	if client.Config == nil {
		client.Config = previous.Config
	}
	if client.Links == nil {
		client.Links = previous.Links
	} else if nullClientLinks(client.Links) && !nullClientLinks(previous.Links) {
		// Old rows may store null. Only an explicit array may replace existing links.
		return nil, common.NewError("invalid links")
	}
	return &previous, nil
}

// A revision-checked card echoes the displayed switch even on a remark edit.
// A changed value or an explicit switch event overrides the pause. Token
// writes, like bulk patches, express intent by including enable.
func restoreClientPause(client, previous *model.Client, request *configSave) error {
	var input struct {
		Enable         *bool `json:"enable"`
		EnableExplicit bool  `json:"enableExplicit"`
	}
	if err := json.Unmarshal(request.data, &input); err != nil {
		return err
	}
	if input.Enable != nil && (request.clientBase == nil || input.EnableExplicit || client.Enable != previous.Enable) {
		client.ExplicitDisable = !client.Enable
		return nil
	}
	client.Enable = previous.Enable
	client.QuotaPaused = previous.QuotaPaused
	if client.QuotaPaused && resetsUsage(client) {
		client.QuotaPaused = false
		client.Enable = client.Expiry <= 0 || client.Expiry > time.Now().Unix()
	}
	return nil
}

func setConfigIdentity(client, previous *model.Client) error {
	if client.Name == "" || len(client.Config) < 2 {
		return nil
	}
	if previous != nil && previous.Name == client.Name && bytes.Equal(previous.Config, client.Config) {
		return nil
	}
	var configs, old map[string]map[string]interface{}
	if err := json.Unmarshal(client.Config, &configs); err != nil {
		return err
	}
	if previous != nil && len(previous.Config) > 0 {
		if err := json.Unmarshal(previous.Config, &old); err != nil {
			return err
		}
	}
	for kind, cfg := range configs {
		key := "name"
		if _, found := cfg[key]; !found {
			key = "username"
		}
		if _, ok := cfg[key]; !ok {
			continue
		}
		// New credentials and derived identities follow the client name.
		// An existing independent login survives edits and form normalization.
		login, _ := old[kind][key].(string)
		if previous != nil && login != "" && login != previous.Name {
			cfg[key] = login
		} else {
			cfg[key] = client.Name
		}
	}
	newConfig, err := json.Marshal(configs)
	if err != nil {
		return err
	}
	client.Config = newConfig
	return nil
}

// Membership and authentication changes require a core refresh. Link
// order and remarks affect the subscription even if membership is unchanged.
func clientInboundChanges(previous, client *model.Client) ([]uint, bool, error) {
	var oldIDs, newIDs []uint
	if err := json.Unmarshal(previous.Inbounds, &oldIDs); err != nil {
		return nil, false, err
	}
	if err := json.Unmarshal(client.Inbounds, &newIDs); err != nil {
		return nil, false, err
	}
	identityChanged := previous.Name != client.Name || !bytes.Equal(previous.Config, client.Config)
	relink := identityChanged || previous.Remark != client.Remark || !slices.Equal(oldIDs, newIDs)
	// A drain or scheduled renewal can already have rolled the old counters.
	// The listener may still exclude the client from the exhausted period.
	now := time.Now().Unix()
	reopened := previous.Volume > 0 && usageCycleOpen(previous, now) && client.NextReset > now && client.HasAccessAt(now)
	if identityChanged || reopened || client.AccessChanged(previous, now) {
		return common.UnionUintArray(oldIDs, newIDs), relink, nil
	}
	return common.DiffUintArray(oldIDs, newIDs), relink, nil
}
