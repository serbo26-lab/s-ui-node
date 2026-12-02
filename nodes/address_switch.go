package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodes/addresses"
	"github.com/gofrs/uuid/v5"
	"gorm.io/gorm"
)

type AddressSwitchRequest struct {
	NodeID          uint   `json:"node_id"`
	ExpectedVersion uint64 `json:"expected_version"`
	RequestKey      string `json:"request_key"`
	IP              string `json:"ip"`
}

func SwitchNodeAddress(request AddressSwitchRequest, actor string) error {
	ip, err := addresses.CanonicalIP(request.IP)
	if err != nil {
		return err
	}
	if _, err := uuid.FromString(request.RequestKey); err != nil {
		return errors.New("node_address_request_invalid")
	}
	lock := resourceLock(request.NodeID)
	lock.Lock()
	defer lock.Unlock()
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		node, err := addressPoolNode(tx, request.NodeID)
		if err != nil {
			return err
		}
		var previous model.NodeAddressChange
		if found := tx.Where("node_id = ? AND request_key = ?", node.Id, request.RequestKey).Find(&previous); found.Error != nil {
			return found.Error
		} else if found.RowsAffected != 0 {
			if previous.TargetIP != ip {
				return errors.New("node_address_request_conflict")
			}
			return nil
		}
		_, domain, pool, err := addressPoolForSave(tx, node.Id, request.ExpectedVersion)
		if err != nil {
			return err
		}
		if !addressPoolMatches(pool, node, domain) {
			return errors.New("node_address_target_changed")
		}
		members, err := loadAddressMembers(tx, node.Id)
		if err != nil {
			return err
		}
		if !addressMemberExists(members, ip) {
			return errors.New("node_address_not_in_pool")
		}
		if ip == pool.PublishedIP {
			return nil
		}
		if err := createAddressChange(tx, &pool, request.RequestKey, ip, "manual", time.Now().Unix()); err != nil {
			return err
		}
		body, _ := json.Marshal(request)
		if err := tx.Create(&model.Changes{DateTime: time.Now().Unix(), Actor: actor, Key: "node-addresses", Action: "switch", Obj: body}).Error; err != nil {
			return err
		}
		return database.QueueNodeTasks(tx, []uint{node.Id}, "resources")
	})
}

func addressPoolMatches(pool model.NodeAddressPool, node model.Node, domain model.NodeDomainBinding) bool {
	return domain.Mode == "managed" && domain.FQDN == domain.AppliedFQDN &&
		pool.DomainGeneration == domain.Generation && pool.ManagementGeneration == node.ManagementGeneration
}

func createAddressChange(tx *gorm.DB, pool *model.NodeAddressPool, key, ip, kind string, now int64) error {
	change := model.NodeAddressChange{NodeId: pool.NodeId, RequestKey: key, PreviousIP: pool.PublishedIP,
		TargetIP: ip, Kind: kind, State: "pending", DomainGeneration: pool.DomainGeneration,
		ManagementGeneration: pool.ManagementGeneration, CreatedAt: now}
	if err := tx.Create(&change).Error; err != nil {
		return err
	}
	pool.PendingId, pool.LastError = change.Id, ""
	pool.Version++
	return tx.Save(pool).Error
}

// Called only by the existing resource worker while holding its node lock and lease.
// Reading the owned record first also prevents an older restored backup reverting DNS.
func reconcileAddressPool(ctx context.Context, node model.Node, domain *model.NodeDomainBinding) (handled bool, failure error) {
	db := database.GetDB()
	var pool model.NodeAddressPool
	found := db.Where(whereNodeID, node.Id).Find(&pool)
	if found.Error != nil || found.RowsAffected == 0 {
		return false, found.Error
	}
	if !addressPoolMatches(pool, node, *domain) {
		return false, invalidateAddressPool(db, pool)
	}
	refreshAddressInventoryIfDue(ctx, node)
	defer func() {
		if failure != nil {
			_ = recordAddressFailure(db, pool, safeResourceError(failure))
		}
	}()
	members, err := loadAddressMembers(db, node.Id)
	if err != nil {
		return true, err
	}
	profile, record, actual, err := readAddressRecord(ctx, node.Id, *domain, members)
	if err != nil {
		return true, err
	}
	if err := synchronizeAddressCheckpoint(db, &pool, domain, record, actual.Content); err != nil {
		return true, err
	}
	if err := prepareAutomaticAddressChange(db, &pool, members, time.Now().Unix()); err != nil {
		return true, err
	}
	if pool.PendingId == 0 {
		return true, nil
	}
	var change model.NodeAddressChange
	if err := db.First(&change, pool.PendingId).Error; err != nil {
		return true, err
	}
	if change.DomainGeneration != domain.Generation || change.ManagementGeneration != node.ManagementGeneration || !addressMemberExists(members, change.TargetIP) {
		return true, errors.New("node_address_target_changed")
	}
	if _, err := ensureResourceRecord(ctx, node.Id, profile, domain.ZoneId, domain.FQDN, "A", change.TargetIP); err != nil {
		return true, err
	}
	// An acknowledged write is followed by a read; a lost acknowledgement retries
	// this same durable target instead of selecting another random address.
	_, record, actual, err = readAddressRecord(ctx, node.Id, *domain, members)
	if err != nil {
		return true, err
	}
	if actual.Content != change.TargetIP {
		return true, errors.New("node_address_dns_changed")
	}
	return true, synchronizeAddressCheckpoint(db, &pool, domain, record, actual.Content)
}

func recordAddressFailure(db *gorm.DB, pool model.NodeAddressPool, code string) error {
	if pool.LastError == code && !pool.Automatic && pool.PendingId == 0 {
		return nil
	}
	return db.Transaction(func(tx *gorm.DB) error {
		updates := map[string]interface{}{"last_error": code}
		if code == "node_address_dns_changed" {
			updates["automatic"], updates["next_switch_at"], updates["pending_id"], updates["version"] = false, 0, 0, pool.Version+1
		}
		result := tx.Model(&model.NodeAddressPool{}).Where("node_id = ? AND version = ?", pool.NodeId, pool.Version).Updates(updates)
		if result.Error != nil || result.RowsAffected == 0 {
			return result.Error
		}
		if code == "node_address_dns_changed" && pool.PendingId != 0 {
			return tx.Model(&model.NodeAddressChange{}).Where("id = ?", pool.PendingId).Updates(map[string]interface{}{"state": "cancelled", "completed_at": time.Now().Unix(), "last_error": code}).Error
		}
		if pool.PendingId != 0 {
			return tx.Model(&model.NodeAddressChange{}).Where("id = ?", pool.PendingId).Update("last_error", code).Error
		}
		return nil
	})
}

func readAddressRecord(ctx context.Context, id uint, domain model.NodeDomainBinding, members []addresses.Member) (model.NodeDNSProfile, model.NodeDNSRecord, resourceRecord, error) {
	db := database.GetDB()
	var profile model.NodeDNSProfile
	var record model.NodeDNSRecord
	var actual resourceRecord
	if err := db.First(&profile, domain.ProfileId).Error; err != nil {
		return profile, record, actual, err
	}
	if err := verifyResourceZone(ctx, profile, domain.ZoneId, domain.FQDN); err != nil {
		return profile, record, actual, err
	}
	query := db.Where("node_id = ? AND profile_id = ? AND zone_id = ? AND name = ? AND type = ? AND retired = ?", id, profile.Id, domain.ZoneId, domain.FQDN, "A", false)
	if err := query.First(&record).Error; err != nil {
		return profile, record, actual, err
	}
	var list []resourceRecord
	path := cloudflareZonesPath + domain.ZoneId + "/dns_records?name=" + url.QueryEscape(domain.FQDN) + "&per_page=100"
	if err := cfResource(ctx, profile, "GET", path, nil, &list); err != nil {
		return profile, record, actual, err
	}
	count := 0
	for _, candidate := range list {
		if !strings.EqualFold(candidate.Name, domain.FQDN) {
			continue
		}
		if candidate.Id != record.RemoteId || candidate.Type != "A" || candidate.Comment != record.Owner || candidate.Proxied || !addressMemberExists(members, candidate.Content) {
			return profile, record, actual, errors.New("node_address_dns_changed")
		}
		actual, count = candidate, count+1
	}
	if count != 1 || len(list) >= 100 {
		return profile, record, actual, errors.New("node_address_dns_changed")
	}
	return profile, record, actual, nil
}

func synchronizeAddressCheckpoint(db *gorm.DB, pool *model.NodeAddressPool, domain *model.NodeDomainBinding, record model.NodeDNSRecord, actual string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var current model.NodeAddressPool
		if err := tx.First(&current, whereNodeID, pool.NodeId).Error; err != nil {
			return err
		}
		if current.Version != pool.Version {
			return errors.New("node_address_version_conflict")
		}
		now := time.Now().Unix()
		hold, err := acknowledgeAddressChange(tx, current, actual, now)
		if err != nil || hold {
			return err
		}
		changed := current.PublishedIP != actual || current.PendingId != 0 || current.LastError != "" || current.CheckedAt == 0
		if !changed {
			return nil
		}
		switched := current.PublishedIP != actual
		current.PublishedIP, current.PendingId, current.LastError = actual, 0, ""
		current.CheckedAt = now
		if switched {
			current.LastSwitchAt, current.NextSwitchAt = now, 0
			if current.Automatic {
				current.NextSwitchAt = now + current.IntervalSeconds
			}
		}
		current.Version++
		if err := tx.Save(&current).Error; err != nil {
			return err
		}
		if err := tx.Model(&record).Updates(map[string]interface{}{"content": actual, "target_content": actual}).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.NodeDomainBinding{}).Where("node_id = ? AND generation = ?", current.NodeId, domain.Generation).Update("expected_ip", actual).Error; err != nil {
			return err
		}
		*pool, domain.ExpectedIP = current, actual
		return pruneAddressChanges(tx, current.NodeId)
	})
}

func prepareAutomaticAddressChange(db *gorm.DB, pool *model.NodeAddressPool, members []addresses.Member, now int64) error {
	if pool.PendingId != 0 || !pool.Automatic || pool.NextSwitchAt == 0 || pool.NextSwitchAt > now {
		return nil
	}
	ip, exists := addresses.Select(members, pool.PublishedIP, pool.Method, nil)
	if !exists {
		pool.NextSwitchAt = now + pool.IntervalSeconds
		return db.Model(pool).Update("next_switch_at", pool.NextSwitchAt).Error
	}
	key, err := uuid.NewV4()
	if err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error { return createAddressChange(tx, pool, key.String(), ip, "automatic", now) })
}

func invalidateAddressPool(db *gorm.DB, pool model.NodeAddressPool) error {
	if !pool.Automatic && pool.PendingId == 0 && pool.LastError == "node_address_target_changed" {
		return nil
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if pool.PendingId != 0 {
			if err := tx.Model(&model.NodeAddressChange{}).Where("id = ?", pool.PendingId).
				Updates(map[string]interface{}{"state": "cancelled", "completed_at": time.Now().Unix(), "last_error": "node_address_target_changed"}).Error; err != nil {
				return err
			}
		}
		return tx.Model(&pool).Updates(map[string]interface{}{"automatic": false, "pending_id": 0, "next_switch_at": 0, "version": pool.Version + 1, "last_error": "node_address_target_changed"}).Error
	})
}

func pruneAddressChanges(tx *gorm.DB, id uint) error {
	var cutoff model.NodeAddressChange
	found := tx.Where(whereNodeID, id).Order("id DESC").Offset(199).Limit(1).Find(&cutoff)
	if found.Error != nil || found.RowsAffected == 0 {
		return found.Error
	}
	return tx.Where("node_id = ? AND id < ? AND state <> ?", id, cutoff.Id, "pending").Delete(&model.NodeAddressChange{}).Error
}

func acknowledgeAddressChange(tx *gorm.DB, pool model.NodeAddressPool, actual string, now int64) (bool, error) {
	if pool.PendingId == 0 {
		return false, nil
	}
	var change model.NodeAddressChange
	if err := tx.First(&change, pool.PendingId).Error; err != nil {
		return false, err
	}
	if actual == change.PreviousIP && change.State != "cancelling" {
		return true, nil
	}
	state := "cancelled"
	if actual == change.TargetIP {
		state = "done"
	}
	return false, tx.Model(&change).Updates(map[string]interface{}{"state": state, "completed_at": now, "last_error": ""}).Error
}
