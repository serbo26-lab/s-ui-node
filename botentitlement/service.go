package botentitlement

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/alireza0/s-ui/botintegration"
	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

type Service struct {
	db  *gorm.DB
	now func() time.Time
}

func New(db *gorm.DB) *Service { return &Service{db: db, now: time.Now} }

func authenticate(tx *gorm.DB, token, panelID, kind string, now int64) (botintegration.Principal, error) {
	actor, err := botintegration.Authenticate(tx, token, now)
	if err != nil {
		return actor, err
	}
	if err := botintegration.RequireCommand(tx, actor, kind); err != nil {
		return actor, err
	}
	var identity model.BotPanelIdentity
	if err := tx.First(&identity, "id=?", 1).Error; err != nil {
		return actor, err
	}
	if identity.PanelID != panelID {
		return actor, botintegration.ErrUnavailable
	}
	return actor, nil
}

// Execute commits desired access, its immutable decision and propagation work
// together. It performs no core mutation or remote I/O inside this transaction.
func (s *Service) Execute(ctx context.Context, token string, request Request) (Result, error) {
	if err := request.Validate(); err != nil {
		return Result{}, err
	}
	now := s.now().Unix()
	if now <= 0 || now > lastTimestamp {
		return Result{}, botintegration.ErrInput
	}
	var result Result
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		actor, err := authenticate(tx, token, request.Command.PanelID, request.Command.Kind, now)
		if err != nil {
			return err
		}
		operation, sequence, replay, err := accept(tx, actor, request, now)
		if err != nil {
			return err
		}
		if !replay {
			if err := decide(tx, actor, operation, request, sequence, now); err != nil {
				return err
			}
		}
		result, err = readResult(tx, operation, request.Execution.ID, now)
		return err
	})
	return result, err
}

func accept(tx *gorm.DB, actor botintegration.Principal, request Request, now int64) (model.BotEntitlementOperation, int64, bool, error) {
	encoded, digest, err := Canonical(request.Command)
	if err != nil {
		return model.BotEntitlementOperation{}, 0, false, err
	}
	var operation model.BotEntitlementOperation
	err = tx.Where("integration_id=? AND operation_id=?", actor.IntegrationID(), request.Command.OperationID).Take(&operation).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return enrollOperation(tx, actor, request, encoded, digest, now)
	}
	if err != nil {
		return operation, 0, false, err
	}
	if _, err := decodeCommand(operation); err != nil {
		return operation, 0, false, err
	}
	if operation.CommandHash != digest || operation.CommandJSON != encoded {
		return operation, 0, false, ErrConflict
	}
	return acceptAttempt(tx, operation, request)
}

func enrollOperation(tx *gorm.DB, actor botintegration.Principal, request Request, encoded, digest string, now int64) (model.BotEntitlementOperation, int64, bool, error) {
	operation := model.BotEntitlementOperation{IntegrationID: actor.IntegrationID(), OperationID: request.Command.OperationID,
		OrderRef: request.Command.OrderRef, CustomerRef: request.Command.CustomerRef, SubscriptionID: request.Command.SubscriptionID,
		Kind: request.Command.Kind, CommandJSON: encoded, CommandHash: digest, CreatedAt: now}
	if request.Execution.PreviousID != "" {
		return operation, 0, false, ErrAttempt
	}
	if _, err := loadState(tx, actor, operation.CustomerRef, operation.SubscriptionID); err != nil {
		return operation, 0, false, err
	}
	var occupied int64
	if operation.OrderRef != nil {
		if err := tx.Model(&model.BotEntitlementOperation{}).Where("integration_id=? AND order_ref=?", operation.IntegrationID, *operation.OrderRef).Count(&occupied).Error; err != nil {
			return operation, 0, false, err
		}
		if occupied != 0 {
			return operation, 0, false, ErrConflict
		}
	}
	if err := tx.Model(&model.BotEntitlementAttempt{}).Where("integration_id=? AND attempt_id=?", operation.IntegrationID, request.Execution.ID).Count(&occupied).Error; err != nil {
		return operation, 0, false, err
	}
	if occupied != 0 {
		return operation, 0, false, ErrAttempt
	}
	return operation, 1, false, tx.Create(&operation).Error
}

func acceptAttempt(tx *gorm.DB, operation model.BotEntitlementOperation, request Request) (model.BotEntitlementOperation, int64, bool, error) {
	var stored model.BotEntitlementAttempt
	err := tx.Where("integration_id=? AND attempt_id=?", operation.IntegrationID, request.Execution.ID).Take(&stored).Error
	if err == nil {
		if stored.OperationID != operation.OperationID {
			return operation, 0, false, ErrAttempt
		}
		if _, err := decodeAttempt(operation, stored); err != nil {
			return operation, 0, false, err
		}
		encoded, digest, err := Canonical(request)
		if err != nil {
			return operation, 0, false, err
		}
		if stored.OperationID != operation.OperationID || stored.RequestHash != digest || stored.RequestJSON != encoded {
			return operation, 0, false, ErrAttempt
		}
		return operation, stored.Sequence, true, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return operation, 0, false, err
	}
	var latest model.BotEntitlementAttempt
	if err := tx.Where("integration_id=? AND operation_id=?", operation.IntegrationID, operation.OperationID).Order("sequence DESC").Take(&latest).Error; err != nil {
		return operation, 0, false, botintegration.ErrProjection
	}
	if _, err := decodeAttempt(operation, latest); err != nil {
		return operation, 0, false, err
	}
	if latest.State == "committed" {
		return operation, 0, false, ErrFinished
	}
	if request.Execution.PreviousID != latest.AttemptID || latest.Sequence >= math.MaxInt64 {
		return operation, 0, false, ErrAttempt
	}
	return operation, latest.Sequence + 1, false, nil
}

func decide(tx *gorm.DB, actor botintegration.Principal, operation model.BotEntitlementOperation, request Request, sequence, now int64) error {
	before, err := loadState(tx, actor, operation.CustomerRef, operation.SubscriptionID)
	if err != nil {
		return err
	}
	client, policy, code, err := plan(tx, actor, before, request, now)
	if err != nil {
		return err
	}
	encoded, digest, err := Canonical(request)
	if err != nil {
		return err
	}
	attempt := model.BotEntitlementAttempt{IntegrationID: operation.IntegrationID, OperationID: operation.OperationID,
		AttemptID: request.Execution.ID, Sequence: sequence, RequestJSON: encoded, RequestHash: digest,
		State: "rejected", Code: code, BeforeRevision: &before.revision, CreatedAt: now}
	if code != "" {
		return tx.Create(&attempt).Error
	}
	after, generation, err := saveDesired(tx, before, client, policy, request.Command.Kind == botintegration.RenewCommand && request.Command.Renew.AutoReset, now)
	if err != nil {
		return err
	}
	attempt.State, attempt.AfterRevision = "committed", &after.revision
	if err := tx.Create(&attempt).Error; err != nil {
		return err
	}
	effect := Effect{Before: snapshot(before.client, before.control, before.revision, now),
		After: snapshot(after.client, after.control, after.revision, now), CommittedAt: time.Unix(now, 0).UTC(), TrafficAction: "preserve"}
	if request.Command.Renew != nil {
		effect.TrafficAction = request.Command.Renew.TrafficAction
	}
	encoded, digest, err = Canonical(effect)
	if err != nil {
		return err
	}
	return tx.Create(&model.BotEntitlementEffect{IntegrationID: operation.IntegrationID, OperationID: operation.OperationID,
		AttemptID: attempt.AttemptID, EffectJSON: encoded, EffectHash: digest, WorkGeneration: generation, CreatedAt: now}).Error
}

func plan(tx *gorm.DB, actor botintegration.Principal, before nativeState, request Request, now int64) (model.Client, model.BotAccessControl, string, error) {
	if before.binding.ProfileID != request.Command.ProfileID {
		return before.client, before.control, "profile_conflict", nil
	}
	if before.revision != request.Execution.ExpectedRevision {
		return before.client, before.control, "revision_conflict", nil
	}
	if request.Command.Kind == botintegration.ControlCommand {
		client, policy, code := planControl(before.client, before.control, *request.Command.Control, now)
		return client, policy, code, nil
	}
	if before.binding.Kind != "paid" {
		return before.client, before.control, "subscription_kind", nil
	}
	profile, err := botintegration.CurrentProfile(tx, actor, request.Command.ProfileID)
	if err != nil {
		return before.client, before.control, "", err
	}
	if !profile.Enabled || profile.Revision != *request.Execution.ProfileRevision {
		return before.client, before.control, "profile_revision_conflict", nil
	}
	if request.Command.Renew.AutoReset {
		if err := knownCounters(tx, before.client.Id); err != nil {
			if errors.Is(err, botintegration.ErrProjection) {
				return before.client, before.control, "traffic_counters_unavailable", nil
			}
			return before.client, before.control, "", err
		}
	}
	client, policy, code := planRenewal(before.client, before.control, *request.Command.Renew, now)
	return client, policy, code, nil
}
