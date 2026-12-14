package botentitlement

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/alireza0/s-ui/botintegration"
	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

func decodeCommand(value model.BotEntitlementOperation) (Command, error) {
	var command Command
	if strictDecode(strings.NewReader(value.CommandJSON), &command) != nil || command.Validate() != nil {
		return command, botintegration.ErrProjection
	}
	encoded, digest, err := Canonical(command)
	if err != nil || encoded != value.CommandJSON || digest != value.CommandHash ||
		command.OperationID != value.OperationID || command.CustomerRef != value.CustomerRef || command.SubscriptionID != value.SubscriptionID ||
		command.Kind != value.Kind || !sameOptional(command.OrderRef, value.OrderRef) || value.CreatedAt <= 0 {
		return command, botintegration.ErrProjection
	}
	return command, nil
}

func sameOptional(left, right *string) bool {
	return (left == nil && right == nil) || (left != nil && right != nil && *left == *right)
}

func decodeAttempt(operation model.BotEntitlementOperation, value model.BotEntitlementAttempt) (Request, error) {
	var request Request
	if strictDecode(strings.NewReader(value.RequestJSON), &request) != nil || request.Validate() != nil {
		return request, botintegration.ErrProjection
	}
	encoded, digest, err := Canonical(request)
	_, commandHash, commandErr := Canonical(request.Command)
	if err != nil || commandErr != nil || commandHash != operation.CommandHash ||
		encoded != value.RequestJSON || digest != value.RequestHash || value.IntegrationID != operation.IntegrationID ||
		value.OperationID != operation.OperationID || value.AttemptID != request.Execution.ID || value.Sequence <= 0 ||
		value.CreatedAt < operation.CreatedAt || value.BeforeRevision == nil || *value.BeforeRevision <= 0 ||
		!validDecision(value) {
		return request, botintegration.ErrProjection
	}
	return request, nil
}

func validDecision(value model.BotEntitlementAttempt) bool {
	if value.State == "committed" {
		return value.Code == "" && value.AfterRevision != nil && *value.AfterRevision >= *value.BeforeRevision
	}
	return value.State == "rejected" && value.Code != "" && value.AfterRevision == nil
}

func readEffect(tx *gorm.DB, operation model.BotEntitlementOperation) (*Effect, *model.BotEntitlementEffect, error) {
	var stored model.BotEntitlementEffect
	err := tx.Where("integration_id=? AND operation_id=?", operation.IntegrationID, operation.OperationID).Take(&stored).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var value Effect
	if strictDecode(strings.NewReader(stored.EffectJSON), &value) != nil {
		return nil, nil, botintegration.ErrProjection
	}
	encoded, digest, err := Canonical(value)
	if err != nil || encoded != stored.EffectJSON || digest != stored.EffectHash || stored.WorkGeneration <= 0 || value.CommittedAt.Unix() != stored.CreatedAt {
		return nil, nil, botintegration.ErrProjection
	}
	var decision model.BotEntitlementAttempt
	if err := tx.Where("integration_id=? AND operation_id=? AND attempt_id=?", operation.IntegrationID, operation.OperationID, stored.AttemptID).Take(&decision).Error; err != nil {
		return nil, nil, botintegration.ErrProjection
	}
	request, err := decodeAttempt(operation, decision)
	if err != nil || decision.State != "committed" || decision.CreatedAt != stored.CreatedAt || value.Before.Revision != *decision.BeforeRevision || value.After.Revision != *decision.AfterRevision {
		return nil, nil, botintegration.ErrProjection
	}
	trafficAction := "preserve"
	if request.Command.Renew != nil {
		trafficAction = request.Command.Renew.TrafficAction
	}
	if value.TrafficAction != trafficAction {
		return nil, nil, botintegration.ErrProjection
	}
	return &value, &stored, nil
}

func readResult(tx *gorm.DB, operation model.BotEntitlementOperation, attemptID string, now int64) (Result, error) {
	command, err := decodeCommand(operation)
	if err != nil {
		return Result{}, err
	}
	var selected model.BotEntitlementAttempt
	query := tx.Where("integration_id=? AND operation_id=?", operation.IntegrationID, operation.OperationID)
	if attemptID != "" {
		query = query.Where("attempt_id=?", attemptID)
	}
	if err := query.Order("sequence DESC").Take(&selected).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) && attemptID != "" {
			return Result{}, botintegration.ErrUnavailable
		}
		return Result{}, botintegration.ErrProjection
	}
	if _, err := decodeAttempt(operation, selected); err != nil {
		return Result{}, err
	}
	effect, stored, err := readEffect(tx, operation)
	if err != nil || (selected.State == "committed" && effect == nil) {
		return Result{}, botintegration.ErrProjection
	}
	result := Result{Version: command.Version, PanelID: command.PanelID, OperationID: command.OperationID,
		OrderRef: command.OrderRef, CustomerRef: command.CustomerRef, SubscriptionID: command.SubscriptionID,
		Kind: command.Kind, CommandHash: operation.CommandHash, State: "rejected", Effect: effect,
		Attempt: AttemptResult{ID: selected.AttemptID, RequestHash: selected.RequestHash, Sequence: selected.Sequence,
			State: selected.State, Code: selected.Code, BeforeRevision: selected.BeforeRevision, AfterRevision: selected.AfterRevision,
			CreatedAt: time.Unix(selected.CreatedAt, 0).UTC()}}
	if effect != nil {
		result.State = "committed"
	}
	result.Propagation, err = propagation(tx, operation.SubscriptionID, stored, now)
	return result, err
}

// Lookup is a durable receipt read. Retiring a native client does not erase the
// owner's financial decision; revoked credentials cannot recover any receipt.
func (s *Service) Lookup(ctx context.Context, token, customer, operationID, attemptID string) (Result, error) {
	if !botintegration.ValidReference(customer) || !botintegration.ValidReference(operationID) || (attemptID != "" && !botintegration.ValidReference(attemptID)) {
		return Result{}, botintegration.ErrInput
	}
	var result Result
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		actor, err := botintegration.Authenticate(tx, token, s.now().Unix())
		if err != nil {
			return err
		}
		var operation model.BotEntitlementOperation
		err = tx.Where("integration_id=? AND customer_ref=? AND operation_id=?", actor.IntegrationID(), customer, operationID).Take(&operation).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return botintegration.ErrUnavailable
		}
		if err != nil {
			return err
		}
		if err := botintegration.RequireCommand(tx, actor, operation.Kind); err != nil {
			return err
		}
		result, err = readResult(tx, operation, attemptID, s.now().Unix())
		return err
	})
	return result, err
}
