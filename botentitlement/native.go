package botentitlement

import (
	"encoding/json"
	"errors"
	"math"
	"slices"

	"github.com/alireza0/s-ui/botintegration"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodes"
	"gorm.io/gorm"
)

type nativeState struct {
	binding  model.BotSubscriptionBinding
	client   model.Client
	control  model.BotAccessControl
	revision int64
}

const subscriptionKey = "subscription_id=?"

func loadState(tx *gorm.DB, actor botintegration.Principal, customer, id string) (nativeState, error) {
	var state nativeState
	var err error
	state.binding, err = botintegration.ResolveBinding(tx, actor, customer, id)
	if err != nil {
		return state, err
	}
	if err := tx.First(&state.client, *state.binding.ClientID).Error; err != nil {
		return state, err
	}
	if err := knownAccess(tx, state.client.Id); err != nil {
		return state, err
	}
	state.control, err = loadControl(tx, id)
	if err != nil {
		return state, err
	}
	var revision model.BotClientRevision
	if err := tx.Where(subscriptionKey, id).Take(&revision).Error; err != nil || revision.Revision <= 0 {
		return state, botintegration.ErrProjection
	}
	state.revision = revision.Revision
	return state, nil
}

func knownAccess(tx *gorm.DB, id uint) error {
	var count int64
	err := tx.Model(&model.Client{}).Where(`id=? AND typeof(enable)='integer' AND enable IN (0,1)
	 AND typeof(expiry)='integer' AND expiry>=0 AND expiry<=?
	 AND typeof(volume)='integer' AND volume>=0
	 AND typeof(auto_reset)='integer' AND auto_reset IN (0,1)
	 AND typeof(delay_start)='integer' AND delay_start IN (0,1)
	 AND typeof(reset_days)='integer' AND reset_days>=0
	 AND typeof(next_reset)='integer' AND next_reset>=0 AND next_reset<=?
	 AND typeof(node_generation)='integer' AND node_generation>=0`, id, lastTimestamp, lastTimestamp).Count(&count).Error
	if err != nil {
		return err
	}
	if count != 1 {
		return botintegration.ErrProjection
	}
	return nil
}

func loadControl(tx *gorm.DB, id string) (model.BotAccessControl, error) {
	value := model.BotAccessControl{SubscriptionID: id}
	err := tx.Where(subscriptionKey, id).Take(&value).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return value, nil
	}
	if err != nil {
		return value, err
	}
	if (!value.Known && (value.Blocked || value.BlockedUntil != nil)) || (!value.Blocked && value.BlockedUntil != nil) {
		return value, botintegration.ErrProjection
	}
	return value, nil
}

func knownCounters(tx *gorm.DB, id uint) error {
	var count int64
	err := tx.Model(&model.Client{}).Where("id=? AND typeof(up)='integer' AND up>=0 AND typeof(down)='integer' AND down>=0 AND typeof(total_up)='integer' AND total_up>=0 AND typeof(total_down)='integer' AND total_down>=0", id).Count(&count).Error
	if err != nil {
		return err
	}
	if count != 1 {
		return botintegration.ErrProjection
	}
	return nil
}

func saveControl(tx *gorm.DB, value model.BotAccessControl, now int64) error {
	value.UpdatedAt = now
	var count int64
	if err := tx.Model(&model.BotAccessControl{}).Where(subscriptionKey, value.SubscriptionID).Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return tx.Create(&value).Error
	}
	return tx.Model(&model.BotAccessControl{}).Where(subscriptionKey, value.SubscriptionID).
		Updates(map[string]any{"known": value.Known, "blocked": value.Blocked, "blocked_until": value.BlockedUntil,
			"reason": value.Reason, "activation_due": value.ActivationDue, "updated_at": now}).Error
}

func inboundIDs(raw []byte) ([]uint, error) {
	if len(raw) == 0 {
		return []uint{}, nil
	}
	var ids []uint
	if err := json.Unmarshal(raw, &ids); err != nil {
		return nil, botintegration.ErrProjection
	}
	for _, id := range ids {
		if id == 0 {
			return nil, botintegration.ErrProjection
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}

func enqueue(tx *gorm.DB, id string, current []uint) (int64, error) {
	var work model.BotAccessWork
	err := tx.Where(subscriptionKey, id).Take(&work).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		encoded, _ := json.Marshal(current)
		work = model.BotAccessWork{SubscriptionID: id, Requested: 1, InboundsJSON: string(encoded)}
		return work.Requested, tx.Create(&work).Error
	}
	if err != nil {
		return 0, err
	}
	previous, err := inboundIDs([]byte(work.InboundsJSON))
	if err != nil || work.Requested == math.MaxInt64 {
		return 0, botintegration.ErrProjection
	}
	ids := append(previous, current...)
	slices.Sort(ids)
	encoded, _ := json.Marshal(slices.Compact(ids))
	work.Requested++
	err = tx.Model(&work).Updates(map[string]any{"requested": work.Requested, "inbounds_json": string(encoded), "next_attempt": 0, "failures": 0, "last_code": ""}).Error
	return work.Requested, err
}

func saveDesired(tx *gorm.DB, before nativeState, client model.Client, policy model.BotAccessControl, resetUsage bool, now int64) (nativeState, int64, error) {
	ids, err := inboundIDs(before.client.Inbounds)
	if err != nil {
		return nativeState{}, 0, err
	}
	if err := saveControl(tx, policy, now); err != nil {
		return nativeState{}, 0, err
	}
	if err := nodes.PrepareClientResets(tx, []*model.Client{&client}); err != nil {
		return nativeState{}, 0, err
	}
	columns := map[string]any{"enable": client.Enable, "expiry": client.Expiry, "volume": client.Volume, "auto_reset": client.AutoReset,
		"reset_days": client.ResetDays, "next_reset": client.NextReset, "delay_start": client.DelayStart, "node_generation": client.NodeGeneration}
	if resetUsage {
		columns["up"], columns["down"], columns["total_up"], columns["total_down"] = client.Up, client.Down, client.TotalUp, client.TotalDown
	}
	if err := tx.Model(&model.Client{}).Where("id=?", client.Id).Updates(columns).Error; err != nil {
		return nativeState{}, 0, err
	}
	if err := tx.First(&client, client.Id).Error; err != nil {
		return nativeState{}, 0, err
	}
	var revision model.BotClientRevision
	if err := tx.Where(subscriptionKey, before.binding.ID).Take(&revision).Error; err != nil {
		return nativeState{}, 0, err
	}
	generation, err := enqueue(tx, before.binding.ID, ids)
	return nativeState{binding: before.binding, client: client, control: policy, revision: revision.Revision}, generation, err
}
