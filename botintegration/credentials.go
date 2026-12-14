package botintegration

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"regexp"
	"time"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/subscriptionurl"
	"gorm.io/gorm"
)

var tokenPattern = regexp.MustCompile(`^bti_[A-Za-z0-9_-]{43}$`)

const byID = "id = ?"

type Service struct {
	db  *gorm.DB
	now func() time.Time
}

func New(db *gorm.DB) *Service { return &Service{db: db, now: time.Now} }

func randomReference(prefix string) (string, error) {
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(bytes[:]), nil
}

func digest(token string) string {
	value := sha256.Sum256([]byte(token))
	return hex.EncodeToString(value[:])
}

func initializeIdentity(tx *gorm.DB) (model.BotPanelIdentity, error) {
	var identity model.BotPanelIdentity
	if err := tx.First(&identity, byID, 1).Error; err == nil {
		return identity, nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return identity, err
	}
	panelID, err := randomReference("panel_")
	if err != nil {
		return identity, err
	}
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		return identity, err
	}
	identity = model.BotPanelIdentity{ID: 1, PanelID: panelID, CursorKey: base64.RawURLEncoding.EncodeToString(key[:])}
	return identity, tx.Create(&identity).Error
}

// Issue is an explicit operator action, never an HTTP read or startup hook.
// An existing integration rotates its credential without changing identity or grants.
func (s *Service) Issue(ctx context.Context, integrationID string, groups []string, expiresAt int64) (IssuedCredential, error) {
	var issued IssuedCredential
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return issued, err
	}
	issued.Token = "bti_" + base64.RawURLEncoding.EncodeToString(secret[:])
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		identity, err := initializeIdentity(tx)
		if err != nil {
			return err
		}
		if integrationID == "" {
			if len(groups) == 0 || len(groups) > 100 || (expiresAt != 0 && expiresAt <= s.now().Unix()) {
				return ErrInput
			}
			integrationID, err = randomReference("bi_")
			if err != nil {
				return err
			}
			integration := model.BotIntegration{ID: integrationID, Enabled: true, ExpiresAt: expiresAt}
			if err := tx.Create(&integration).Error; err != nil {
				return err
			}
			if err := enrollGroups(tx, integrationID, groups); err != nil {
				return err
			}
		} else {
			if len(groups) != 0 || expiresAt != 0 {
				return ErrInput
			}
			if _, err := requireIntegration(tx, integrationID, s.now().Unix()); err != nil {
				return err
			}
		}
		credential := model.BotCredential{Digest: digest(issued.Token), IntegrationID: integrationID}
		if err := tx.Create(&credential).Error; err != nil {
			return err
		}
		issued.PanelID, issued.IntegrationID = identity.PanelID, integrationID
		issued.CredentialID = credential.Digest
		return nil
	})
	if err != nil {
		return IssuedCredential{}, err
	}
	return issued, nil
}

func (s *Service) Revoke(ctx context.Context, integrationID string) error {
	result := s.db.WithContext(ctx).Model(&model.BotIntegration{}).Where(byID, integrationID).Update("enabled", false)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrUnavailable
	}
	return nil
}

func (s *Service) RevokeCredential(ctx context.Context, integrationID, credentialID string) error {
	result := s.db.WithContext(ctx).Model(&model.BotCredential{}).
		Where("integration_id = ? AND digest = ?", integrationID, credentialID).Update("revoked", true)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrUnavailable
	}
	return nil
}

func requireIntegration(tx *gorm.DB, id string, now int64) (model.BotIntegration, error) {
	var value model.BotIntegration
	err := tx.Where("id = ? AND enabled = ? AND (expires_at = 0 OR expires_at > ?)", id, true, now).First(&value).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return value, ErrUnauthorized
	}
	return value, err
}

func authorize(tx *gorm.DB, token string, now int64) (model.BotIntegration, error) {
	if !tokenPattern.MatchString(token) {
		return model.BotIntegration{}, ErrUnauthorized
	}
	var credential model.BotCredential
	err := tx.Where("digest = ? AND revoked = ?", digest(token), false).First(&credential).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.BotIntegration{}, ErrUnauthorized
	}
	if err != nil {
		return model.BotIntegration{}, err
	}
	return requireIntegration(tx, credential.IntegrationID, now)
}

func (s *Service) Capabilities(ctx context.Context, token string) (Capabilities, error) {
	value := Capabilities{ContractVersion: "1", Commands: []string{}, LinkFormats: []string{}, MaxPageSize: 100,
		SupportedReads: []string{ListGroups, GetGroup, ListSubscriptions, GetSubscription}}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := authorize(tx, token, s.now().Unix()); err != nil {
			return err
		}
		var identity model.BotPanelIdentity
		if err := tx.First(&identity, byID, 1).Error; err != nil {
			return err
		}
		value.PanelID = identity.PanelID
		base, err := publicSubURI(tx)
		if err != nil {
			return err
		}
		value.LinkFormats = subscriptionurl.Formats(base)
		value.Commands, err = credentialCommands(tx, token)
		if err != nil {
			return err
		}
		return nil
	})
	return value, err
}
