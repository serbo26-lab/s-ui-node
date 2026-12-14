package botintegration

import (
	"context"
	"errors"
	"regexp"

	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

var (
	ErrBindingConflict = errors.New("binding_conflict")
	referencePattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$`)
)

// BindRequest is an explicit local operator decision after confirming ownership.
// The integration credential cannot call Bind or select arbitrary native clients.
type BindRequest struct {
	IntegrationID string
	CustomerRef   string
	ClientID      uint
	Kind          string
}

// BindingReceipt is delivered only to the operator's new private output file.
// It contains no VPN credential, client description, username or subscription URL.
type BindingReceipt struct {
	ID            string `json:"subscription_id"`
	IntegrationID string `json:"integration_id"`
	CustomerRef   string `json:"customer_ref"`
	ClientID      *uint  `json:"native_client_id"`
	ProfileID     string `json:"access_profile_id"`
	Kind          string `json:"kind"`
	CreatedAt     int64  `json:"created_at"`
	RevokedAt     *int64 `json:"revoked_at"`
	RetiredAt     *int64 `json:"retired_at"`
}

func bindingReceipt(value model.BotSubscriptionBinding) BindingReceipt {
	return BindingReceipt{ID: value.ID, IntegrationID: value.IntegrationID, CustomerRef: value.CustomerRef,
		ClientID: value.ClientID, ProfileID: value.ProfileID, Kind: value.Kind, CreatedAt: value.CreatedAt,
		RevokedAt: value.RevokedAt, RetiredAt: value.RetiredAt}
}

func boundProfile(tx *gorm.DB, integration string, client uint) (model.BotGroupProfile, error) {
	var profile model.BotGroupProfile
	err := allowed(tx, integration).Select("bot_group_profiles.*").
		Joins("JOIN clients c ON c.\"group\" = bot_group_profiles.name").Where("c.id = ?", client).First(&profile).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return profile, ErrUnavailable
	}
	return profile, err
}

func validBindRequest(request BindRequest) bool {
	return referencePattern.MatchString(request.IntegrationID) && referencePattern.MatchString(request.CustomerRef) &&
		request.ClientID > 0 && (request.Kind == "paid" || request.Kind == "trial")
}

// Bind never edits the native client. Identical replay returns its reference;
// changed ownership, kind or retired/revoked enrollment requires manual review.
func (s *Service) Bind(ctx context.Context, request BindRequest) (BindingReceipt, error) {
	if !validBindRequest(request) || s.now().Unix() <= 0 {
		return BindingReceipt{}, ErrInput
	}
	var value model.BotSubscriptionBinding
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := requireIntegration(tx, request.IntegrationID, s.now().Unix()); err != nil {
			return err
		}
		profile, err := boundProfile(tx, request.IntegrationID, request.ClientID)
		if err != nil {
			return err
		}
		err = tx.Where("client_id = ?", request.ClientID).First(&value).Error
		if err == nil {
			if value.IntegrationID != request.IntegrationID || value.CustomerRef != request.CustomerRef ||
				value.Kind != request.Kind || value.ProfileID != profile.ID || value.RevokedAt != nil || value.RetiredAt != nil {
				return ErrBindingConflict
			}
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		id, err := randomReference("bs_")
		if err != nil {
			return err
		}
		value = model.BotSubscriptionBinding{ID: id, IntegrationID: request.IntegrationID, CustomerRef: request.CustomerRef,
			ClientID: &request.ClientID, ProfileID: profile.ID, Kind: request.Kind, CreatedAt: s.now().Unix()}
		return tx.Create(&value).Error
	})
	if err != nil {
		return BindingReceipt{}, err
	}
	return bindingReceipt(value), nil
}

// Binding is a scoped internal lookup for later projections/commands, not a
// subscription read endpoint. Current grants are checked again on every call.
func (s *Service) Binding(ctx context.Context, token, customer, id string) (BindingReceipt, error) {
	var value model.BotSubscriptionBinding
	if !referencePattern.MatchString(customer) || !referencePattern.MatchString(id) {
		return BindingReceipt{}, ErrInput
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		integration, err := authorize(tx, token, s.now().Unix())
		if err != nil {
			return err
		}
		err = tx.Where("id = ? AND integration_id = ? AND customer_ref = ? AND revoked_at IS NULL AND retired_at IS NULL", id, integration.ID, customer).First(&value).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrUnavailable
		}
		if err != nil {
			return err
		}
		if value.ClientID == nil {
			return ErrUnavailable
		}
		profile, err := boundProfile(tx, integration.ID, *value.ClientID)
		if err == nil && profile.ID != value.ProfileID {
			return ErrUnavailable
		}
		return err
	})
	if err != nil {
		return BindingReceipt{}, err
	}
	return bindingReceipt(value), nil
}

// RevokeBinding disables integration access without disabling the native client
// or erasing history. It also works after the integration/grant was revoked.
func (s *Service) RevokeBinding(ctx context.Context, integration, id string) (BindingReceipt, error) {
	var value model.BotSubscriptionBinding
	if !referencePattern.MatchString(integration) || !referencePattern.MatchString(id) {
		return BindingReceipt{}, ErrInput
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		err := tx.Where("id = ? AND integration_id = ?", id, integration).First(&value).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrUnavailable
		}
		if err != nil || value.RevokedAt != nil {
			return err
		}
		now := s.now().Unix()
		if now < value.CreatedAt {
			return ErrInput
		}
		value.RevokedAt = &now
		return tx.Model(&value).Update("revoked_at", now).Error
	})
	if err != nil {
		return BindingReceipt{}, err
	}
	return bindingReceipt(value), nil
}
