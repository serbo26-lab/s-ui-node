package botentitlement

import (
	"errors"

	"github.com/alireza0/s-ui/botintegration"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodes"
	"gorm.io/gorm"
)

func propagation(tx *gorm.DB, id string, effect *model.BotEntitlementEffect, now int64) (Propagation, error) {
	value := Propagation{LocalState: "not_requested", RemoteState: "not_requested"}
	var clock model.BotClientRevision
	if err := tx.Where("subscription_id=?", id).Take(&clock).Error; err != nil || clock.Revision <= 0 {
		return value, botintegration.ErrProjection
	}
	value.CurrentRevision = &clock.Revision
	if effect == nil {
		return value, nil
	}
	var work model.BotAccessWork
	if err := tx.Where("subscription_id=?", id).Take(&work).Error; err != nil || work.Requested < effect.WorkGeneration || work.Completed < 0 || work.Completed > work.Requested {
		return value, botintegration.ErrProjection
	}
	value.LocalState, value.LastCode = "pending", work.LastCode
	if work.Completed == work.Requested {
		value.LocalState = "applied"
	}
	var binding model.BotSubscriptionBinding
	if err := tx.Where("id=?", id).Take(&binding).Error; err != nil {
		return value, botintegration.ErrProjection
	}
	if binding.ClientID == nil {
		value.LocalState, value.RemoteState = "unavailable", "unavailable"
		return value, nil
	}
	var client model.Client
	if err := tx.First(&client, *binding.ClientID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return value, botintegration.ErrProjection
		}
		return value, err
	}
	var err error
	value.RemoteState, err = nodes.ClientAccessProgress(tx, client, now)
	return value, err
}
