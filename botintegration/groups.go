package botintegration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"unicode/utf8"

	"github.com/alireza0/s-ui/antiabuse/engine"
	ipmodel "github.com/alireza0/s-ui/antiabuse/model"
	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

type groupFacts struct {
	Exists bool
	Nodes  []uint
	IP     IPLimit
}

// Facts come from native exact group membership, not descriptions or client overrides.
// Only explicitly enrolled references are ever materialized or returned.
func nativeFacts(tx *gorm.DB, profiles []model.BotGroupProfile) (map[string]groupFacts, error) {
	result := map[string]groupFacts{}
	names := make([]string, 0, len(profiles))
	for _, profile := range profiles {
		names = append(names, profile.Name)
		result[profile.Name] = groupFacts{Nodes: []uint{}, IP: IPLimit{Mode: "unavailable"}}
	}
	if len(names) == 0 {
		return result, nil
	}
	var known []string
	if err := tx.Raw("SELECT `group` FROM clients WHERE `group` IN ? UNION SELECT `group` FROM node_groups WHERE `group` IN ? UNION SELECT `group` FROM ip_control_groups WHERE `group` IN ?", names, names, names).Scan(&known).Error; err != nil {
		return nil, err
	}
	for _, name := range known {
		value := result[name]
		value.Exists = true
		result[name] = value
	}
	var assignments []struct {
		Group  string
		NodeID uint
	}
	if err := tx.Raw("SELECT ng.`group`, n.id AS node_id FROM node_groups ng JOIN nodes n ON n.id=ng.node_id WHERE ng.`group` IN ? ORDER BY ng.`group` COLLATE BINARY, n.id", names).Scan(&assignments).Error; err != nil {
		return nil, err
	}
	for _, assignment := range assignments {
		value := result[assignment.Group]
		value.Nodes = append(value.Nodes, assignment.NodeID)
		result[assignment.Group] = value
	}
	var settings ipmodel.Settings
	err := tx.First(&settings, "id = ?", 1).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	var rules []ipmodel.GroupRule
	if err := tx.Where("`group` IN ?", names).Find(&rules).Error; err != nil {
		return nil, err
	}
	limits := map[string]uint32{}
	for _, rule := range rules {
		limits[rule.Group] = rule.Limit
	}
	for name, value := range result {
		limit := engine.EffectiveLimit(name, nil, limits, settings.DefaultLimit)
		value.IP = IPLimit{Mode: "unlimited"}
		if settings.Enabled && limit > 0 {
			value.IP = IPLimit{Mode: "limited", Limit: &limit}
		}
		result[name] = value
	}
	return result, nil
}

func fingerprint(value groupFacts) (string, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

func enrollGroups(tx *gorm.DB, integrationID string, names []string) error {
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] || !utf8.ValidString(name) || utf8.RuneCountInString(name) == 0 || utf8.RuneCountInString(name) > 256 {
			return ErrInput
		}
		seen[name] = true
		profile := model.BotGroupProfile{Name: name}
		facts, err := nativeFacts(tx, []model.BotGroupProfile{profile})
		if err != nil {
			return err
		}
		if !facts[name].Exists {
			return ErrUnavailable
		}
		err = tx.Where("name = ?", name).First(&profile).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			profile.ID, err = randomReference("bg_")
			if err != nil {
				return err
			}
			profile.Revision = 1
			profile.Fingerprint, err = fingerprint(facts[name])
			if err != nil {
				return err
			}
			if err := tx.Create(&profile).Error; err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		if err := tx.Create(&model.BotIntegrationGroup{IntegrationID: integrationID, ProfileID: profile.ID}).Error; err != nil {
			return err
		}
	}
	return nil
}

func project(tx *gorm.DB, profiles []model.BotGroupProfile) ([]Profile, error) {
	facts, err := nativeFacts(tx, profiles)
	if err != nil {
		return nil, err
	}
	result := make([]Profile, 0, len(profiles))
	for _, stored := range profiles {
		value := facts[stored.Name]
		current, err := fingerprint(value)
		if err != nil {
			return nil, err
		}
		if current != stored.Fingerprint {
			if stored.Revision == math.MaxInt64 {
				return nil, ErrUnavailable
			}
			changed := tx.Model(&model.BotGroupProfile{}).Where("id = ? AND revision = ?", stored.ID, stored.Revision).
				Updates(map[string]any{"fingerprint": current, "revision": stored.Revision + 1})
			if changed.Error != nil {
				return nil, changed.Error
			}
			if changed.RowsAffected != 1 {
				return nil, ErrUnavailable
			}
			stored.Revision++
		}
		count := int64(len(value.Nodes))
		result = append(result, Profile{ID: stored.ID, Name: stored.Name, Revision: stored.Revision,
			Enabled: value.Exists, Locations: Locations{Count: &count, Availability: "available"}, IPLimit: value.IP})
	}
	return result, nil
}

func allowed(tx *gorm.DB, integrationID string) *gorm.DB {
	return tx.Model(&model.BotGroupProfile{}).Joins("JOIN bot_integration_groups grant_row ON grant_row.profile_id=bot_group_profiles.id").
		Where("grant_row.integration_id = ?", integrationID)
}

func (s *Service) Profile(ctx context.Context, token, id string) (Profile, error) {
	var result Profile
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		integration, err := authorize(tx, token, s.now().Unix())
		if err != nil {
			return err
		}
		var value model.BotGroupProfile
		err = allowed(tx, integration.ID).Select("bot_group_profiles.*").Where("bot_group_profiles.id = ?", id).First(&value).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrUnavailable
		}
		if err != nil {
			return err
		}
		profiles, err := project(tx, []model.BotGroupProfile{value})
		if err == nil {
			result = profiles[0]
		}
		return err
	})
	return result, err
}

func (s *Service) Profiles(ctx context.Context, token string, limit int, cursor string) (Page, error) {
	page := Page{Items: []Profile{}}
	if limit < 1 || limit > 100 {
		return page, ErrInput
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		integration, err := authorize(tx, token, s.now().Unix())
		if err != nil {
			return err
		}
		var identity model.BotPanelIdentity
		if err := tx.First(&identity, "id = ?", 1).Error; err != nil {
			return err
		}
		position, err := decodeCursor(cursor, identity.CursorKey, integration.ID, digest(token), s.now().Unix())
		if err != nil {
			return err
		}
		query := allowed(tx, integration.ID).Select("bot_group_profiles.*")
		if position.ID != "" {
			query = query.Where("(bot_group_profiles.name COLLATE BINARY > ?) OR (bot_group_profiles.name = ? AND bot_group_profiles.id > ?)", position.Name, position.Name, position.ID)
		}
		var values []model.BotGroupProfile
		if err := query.Order("bot_group_profiles.name COLLATE BINARY").Order("bot_group_profiles.id").Limit(limit + 1).Find(&values).Error; err != nil {
			return err
		}
		more := len(values) > limit
		if more {
			values = values[:limit]
		}
		page.Items, err = project(tx, values)
		if err != nil {
			return err
		}
		if more {
			last := values[len(values)-1]
			next, err := encodeCursor(cursorPosition{ID: last.ID, Name: last.Name, Integration: integration.ID, Credential: digest(token), Until: s.now().Unix() + 1800}, identity.CursorKey)
			if err != nil {
				return err
			}
			page.NextCursor = &next
		}
		return nil
	})
	return page, err
}
