package botintegration

import (
	"context"
	"errors"

	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	RenewCommand   = "renew"
	ControlCommand = "access_control"
)

var ErrCommandDenied = errors.New("command_not_allowed")

// Principal cannot be constructed from HTTP fields. Its credential and namespace
// come from a fresh authentication within the caller's transaction.
type Principal struct{ integration, credential string }

func (p Principal) IntegrationID() string { return p.integration }

func ValidReference(value string) bool { return referencePattern.MatchString(value) }

func Authenticate(tx *gorm.DB, token string, now int64) (Principal, error) {
	integration, err := authorize(tx, token, now)
	if err != nil {
		return Principal{}, err
	}
	return Principal{integration: integration.ID, credential: digest(token)}, nil
}

func RequireCommand(tx *gorm.DB, actor Principal, command string) error {
	if command != RenewCommand && command != ControlCommand {
		return ErrCommandDenied
	}
	var count int64
	err := tx.Model(&model.BotCredentialCommand{}).Where("credential_id=? AND command=?", actor.credential, command).Count(&count).Error
	if err != nil {
		return err
	}
	if count != 1 {
		return ErrCommandDenied
	}
	return nil
}

func (s *Service) SetCommandGrant(ctx context.Context, integrationID, credentialID, command string, allowed bool) error {
	if command != RenewCommand && command != ControlCommand {
		return ErrInput
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := requireIntegration(tx, integrationID, s.now().Unix()); err != nil {
			return err
		}
		var credential model.BotCredential
		err := tx.Where("digest=? AND integration_id=? AND revoked=?", credentialID, integrationID, false).First(&credential).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrUnavailable
		}
		if err != nil {
			return err
		}
		value := model.BotCredentialCommand{CredentialID: credentialID, Command: command}
		if allowed {
			return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&value).Error
		}
		return tx.Where("credential_id=? AND command=?", credentialID, command).Delete(&model.BotCredentialCommand{}).Error
	})
}

// ResolveBinding is an internal application port; it does not expose a root
// enrollment route or let a command infer ownership from a native description.
func ResolveBinding(tx *gorm.DB, actor Principal, customer, id string) (model.BotSubscriptionBinding, error) {
	var value model.BotSubscriptionBinding
	if !referencePattern.MatchString(customer) || !referencePattern.MatchString(id) {
		return value, ErrInput
	}
	err := tx.Where("id=? AND integration_id=? AND customer_ref=? AND revoked_at IS NULL AND retired_at IS NULL", id, actor.integration, customer).First(&value).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return value, ErrUnavailable
	}
	if err != nil {
		return value, err
	}
	if value.ClientID == nil {
		return value, ErrUnavailable
	}
	profile, err := boundProfile(tx, actor.integration, *value.ClientID)
	if err == nil && profile.ID != value.ProfileID {
		return value, ErrUnavailable
	}
	return value, err
}

// CurrentProfile refreshes native facts in the command's own transaction. A
// previously returned fingerprint is not a substitute for this execution fence.
func CurrentProfile(tx *gorm.DB, actor Principal, id string) (Profile, error) {
	var stored model.BotGroupProfile
	err := allowed(tx, actor.integration).Select("bot_group_profiles.*").Where("bot_group_profiles.id=?", id).Take(&stored).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Profile{}, ErrUnavailable
	}
	if err != nil {
		return Profile{}, err
	}
	values, err := project(tx, []model.BotGroupProfile{stored})
	if err != nil {
		return Profile{}, err
	}
	return values[0], nil
}

func credentialCommands(tx *gorm.DB, token string) ([]string, error) {
	values := []string{}
	err := tx.Model(&model.BotCredentialCommand{}).Where("credential_id=? AND command IN ?", digest(token), []string{RenewCommand, ControlCommand}).
		Order("command").Pluck("command", &values).Error
	return values, err
}
