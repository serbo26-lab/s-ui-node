package nodes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodeagent"
	"github.com/alireza0/s-ui/nodes/addresses"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type AddressPoolView struct {
	NodeID        uint                         `json:"node_id"`
	Supported     bool                         `json:"supported"`
	ManagedDomain bool                         `json:"managed_domain"`
	ManagementIP  string                       `json:"management_ip"`
	Pool          *model.NodeAddressPool       `json:"pool"`
	Members       []addresses.Member           `json:"members"`
	Inventory     []nodeagent.InterfaceAddress `json:"inventory"`
	ObservedAt    int64                        `json:"observed_at"`
	Changes       []model.NodeAddressChange    `json:"changes"`
}

type AddressPoolRequest struct {
	Action          string             `json:"action,omitempty"`
	NodeID          uint               `json:"node_id"`
	ExpectedVersion uint64             `json:"expected_version"`
	Members         []addresses.Member `json:"members"`
	Automatic       bool               `json:"automatic"`
	Method          string             `json:"method"`
	IntervalSeconds int64              `json:"interval_seconds"`
}

func GetNodeAddresses(ctx context.Context, id uint, refresh bool) (AddressPoolView, error) {
	view := AddressPoolView{NodeID: id, Members: []addresses.Member{}, Inventory: []nodeagent.InterfaceAddress{}, Changes: []model.NodeAddressChange{}}
	db := database.GetDB()
	node, err := resourceNode(db, id)
	if err != nil {
		return view, err
	}
	view.Supported = node.AgentAddressPoolVersion >= 1
	view.ManagementIP = physicalNodeHost(db, node)
	var domain model.NodeDomainBinding
	if err := db.Where(whereNodeID, id).First(&domain).Error; err == nil {
		view.ManagedDomain = domain.Mode == "managed" && domain.State == "ready" && domain.FQDN == domain.AppliedFQDN
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return view, err
	}
	if refresh && view.Supported {
		if err := refreshNodeAddressInventory(ctx, node, true); err != nil {
			return view, err
		}
	}
	var pool model.NodeAddressPool
	if err := db.Where(whereNodeID, id).First(&pool).Error; err == nil {
		view.Pool = &pool
		members, err := loadAddressMembers(db, id)
		if err != nil {
			return view, err
		}
		view.Members = members
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return view, err
	} else {
		initial := domain.ExpectedIP
		if initial == "" {
			initial = view.ManagementIP
		}
		if ip, err := addresses.CanonicalIP(initial); err == nil {
			view.Members = []addresses.Member{{IP: ip, Rotate: true}}
		}
	}
	var inventory model.NodeAddressInventory
	if err := db.Where("node_id = ? AND management_generation = ?", id, node.ManagementGeneration).First(&inventory).Error; err == nil {
		if err := json.Unmarshal(inventory.Addresses, &view.Inventory); err != nil {
			return view, err
		}
		view.ObservedAt = inventory.ObservedAt
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return view, err
	}
	err = db.Where(whereNodeID, id).Order("id DESC").Limit(20).Find(&view.Changes).Error
	return view, err
}

func refreshAddressInventoryIfDue(ctx context.Context, node model.Node) {
	if node.AgentAddressPoolVersion < 1 {
		return
	}
	var inventory model.NodeAddressInventory
	found := database.GetDB().Where(whereNodeID, node.Id).Find(&inventory)
	if found.Error != nil {
		return
	}
	if found.RowsAffected > 0 && inventory.ManagementGeneration == node.ManagementGeneration && time.Since(time.Unix(inventory.ObservedAt, 0)) < time.Minute {
		return
	}
	_ = refreshNodeAddressInventory(ctx, node, false)
}

func loadAddressMembers(db *gorm.DB, id uint) ([]addresses.Member, error) {
	var stored []model.NodeAddress
	if err := db.Where(whereNodeID, id).Order("position ASC").Find(&stored).Error; err != nil {
		return nil, err
	}
	result := make([]addresses.Member, 0, len(stored))
	for _, value := range stored {
		result = append(result, addresses.Member{IP: value.IP, Rotate: value.Rotate})
	}
	return result, nil
}

func refreshNodeAddressInventory(parent context.Context, node model.Node, refresh bool) error {
	if node.AgentAddressPoolVersion < 1 {
		return errors.New("node_address_agent_update_required")
	}
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	client, release, err := controlClient(ctx, node)
	if err != nil {
		return err
	}
	defer release()
	url := node.Address + "/v2/addresses"
	if refresh {
		url += "?refresh=1"
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	response, err := client.Do(request)
	if err != nil {
		return errors.New("node_address_inventory_unavailable")
	}
	defer response.Body.Close()
	var report nodeagent.AddressInventory
	if response.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(response.Body, 128<<10)).Decode(&report) != nil {
		return errors.New("node_address_inventory_unavailable")
	}
	if report.NodeID != uint64(node.Id) || report.Epoch != node.ControlEpoch || report.Version != 1 || report.ObservedAt <= 0 || len(report.Addresses) > 512 {
		return errors.New("node_address_inventory_invalid")
	}
	return persistAddressInventory(node, report)
}

func persistAddressInventory(node model.Node, report nodeagent.AddressInventory) error {
	body, err := json.Marshal(report.Addresses)
	if err != nil {
		return err
	}
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		var count int64
		if err := tx.Model(&model.Node{}).Where("id = ? AND management_generation = ? AND control_epoch = ?", node.Id, node.ManagementGeneration, node.ControlEpoch).Count(&count).Error; err != nil {
			return err
		}
		if count != 1 {
			return errors.New("management_target_changed")
		}
		var old model.NodeAddressInventory
		found := tx.Where(whereNodeID, node.Id).Find(&old)
		if found.Error != nil {
			return found.Error
		}
		if found.RowsAffected > 0 && old.ManagementGeneration == node.ManagementGeneration && old.ObservedAt == report.ObservedAt && bytes.Equal(old.Addresses, body) {
			return nil
		}
		value := model.NodeAddressInventory{NodeId: node.Id, ManagementGeneration: node.ManagementGeneration, ObservedAt: report.ObservedAt, Addresses: body}
		return tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "node_id"}}, UpdateAll: true}).Create(&value).Error
	})
}
func SaveNodeAddresses(request AddressPoolRequest, actor string) error {
	if request.Action == "pause" {
		return pauseNodeAddresses(request.NodeID, request.ExpectedVersion, actor)
	}
	if request.Action != "" && request.Action != "save" {
		return errors.New("node_address_request_invalid")
	}
	members, err := addresses.Normalize(request.Members)
	if err != nil {
		return err
	}
	if err := addresses.ValidateSchedule(request.Method, request.IntervalSeconds); err != nil {
		return err
	}
	lock := resourceLock(request.NodeID)
	lock.Lock()
	defer lock.Unlock()
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		node, domain, pool, err := addressPoolForSave(tx, request.NodeID, request.ExpectedVersion)
		if err != nil {
			return err
		}
		exists := pool.Version != 0
		if !exists || !addressPoolMatches(pool, node, domain) {
			pool.NodeId, pool.PublishedIP, pool.CertificateIP = node.Id, domain.ExpectedIP, domain.ExpectedIP
		}
		if !addressMemberExists(members, pool.PublishedIP) {
			return errors.New("node_address_keep_published_ip")
		}
		oldMembers, err := loadAddressMembers(tx, node.Id)
		if err != nil {
			return err
		}
		if exists && addressPoolMatches(pool, node, domain) && pool.Automatic == request.Automatic && pool.Method == request.Method && pool.IntervalSeconds == request.IntervalSeconds && reflect.DeepEqual(oldMembers, members) && pool.LastError == "" {
			return nil
		}
		if err := validateAddressListeners(tx, node.Id, members); err != nil {
			return err
		}
		pool.Version++
		pool.Automatic, pool.Method, pool.IntervalSeconds = request.Automatic, request.Method, request.IntervalSeconds
		pool.DomainGeneration, pool.ManagementGeneration = domain.Generation, node.ManagementGeneration
		pool.NextSwitchAt, pool.LastError = 0, ""
		if pool.Automatic {
			pool.NextSwitchAt = time.Now().Unix() + pool.IntervalSeconds
		}
		if err := tx.Save(&pool).Error; err != nil {
			return err
		}
		if err := tx.Where(whereNodeID, node.Id).Delete(&model.NodeAddress{}).Error; err != nil {
			return err
		}
		stored := make([]model.NodeAddress, 0, len(members))
		for position, member := range members {
			stored = append(stored, model.NodeAddress{NodeId: node.Id, IP: member.IP, Position: position, Rotate: member.Rotate})
		}
		if err := tx.Create(&stored).Error; err != nil {
			return err
		}
		body, _ := json.Marshal(request)
		if err := tx.Create(&model.Changes{DateTime: time.Now().Unix(), Actor: actor, Key: "node-addresses", Action: "save", Obj: body}).Error; err != nil {
			return err
		}
		return database.QueueNodeTasks(tx, []uint{node.Id}, "resources")
	})
}

func addressMemberExists(members []addresses.Member, ip string) bool {
	for _, member := range members {
		if member.IP == ip {
			return true
		}
	}
	return false
}

func addressPoolNode(tx *gorm.DB, id uint) (model.Node, error) {
	node, err := resourceNode(tx, id)
	if err != nil {
		return node, err
	}
	if node.AgentAddressPoolVersion < 1 {
		return node, errors.New("node_address_agent_update_required")
	}
	var install model.NodeInstallation
	if err := tx.Where(whereNodeID, id).First(&install).Error; err != nil {
		return node, err
	}
	if install.RemovalState != "" || !install.Ready || jobRunning(id) {
		return node, errors.New("node_job_running")
	}
	return node, nil
}

func addressPoolForSave(tx *gorm.DB, id uint, expected uint64) (model.Node, model.NodeDomainBinding, model.NodeAddressPool, error) {
	node, err := addressPoolNode(tx, id)
	var domain model.NodeDomainBinding
	var pool model.NodeAddressPool
	if err != nil {
		return node, domain, pool, err
	}
	if err := tx.Where(whereNodeID, id).First(&domain).Error; err != nil {
		return node, domain, pool, err
	}
	if domain.Mode != "managed" || domain.State != "ready" || domain.FQDN != domain.AppliedFQDN {
		return node, domain, pool, errors.New("node_address_managed_domain_required")
	}
	if err := tx.Where(whereNodeID, id).Find(&pool).Error; err != nil {
		return node, domain, pool, err
	}
	if pool.Version != expected {
		return node, domain, pool, errors.New("node_address_version_conflict")
	}
	if pool.PendingId != 0 {
		return node, domain, pool, errors.New("node_address_change_pending")
	}
	return node, domain, pool, nil
}
