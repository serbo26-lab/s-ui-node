package panel

import (
	"encoding/json"
	"errors"
	"math"
	"net/netip"
	"slices"
	"time"

	"github.com/alireza0/s-ui/antiabuse/engine"
	ipmodel "github.com/alireza0/s-ui/antiabuse/model"
	"github.com/alireza0/s-ui/antiabuse/source"
	"github.com/alireza0/s-ui/database/model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const groupColumn = "`group`"

var ErrConflict = errors.New("ip_control_conflict")
var ErrInvalid = errors.New("ip_control_invalid")

type Configuration struct {
	Revision          uint64              `json:"revision"`
	Enabled           bool                `json:"enabled"`
	DefaultLimit      uint32              `json:"default_limit"`
	ActivitySeconds   uint32              `json:"activity_seconds"`
	TransitionSeconds uint32              `json:"transition_seconds"`
	Groups            []ipmodel.GroupRule `json:"groups"`
	TrustedProxies    []netip.Prefix      `json:"trusted_proxies"`
}

func (c Configuration) Profile() engine.Profile {
	p := engine.DefaultProfile()
	p.Activity = time.Duration(c.ActivitySeconds) * time.Second
	p.Transition = time.Duration(c.TransitionSeconds) * time.Second
	return p
}

func (c Configuration) Validate() error {
	if c.Revision == 0 || c.Revision >= math.MaxInt64 || c.Groups == nil || c.Profile().Validate() != nil || source.ValidateProxies(c.TrustedProxies) != nil {
		return ErrInvalid
	}
	seen := map[string]bool{}
	for _, group := range c.Groups {
		if group.Group == "" || seen[group.Group] {
			return ErrInvalid
		}
		seen[group.Group] = true
	}
	return nil
}

type Store struct{ db *gorm.DB }

func NewStore(db *gorm.DB) *Store { return &Store{db: db} }

// Initialize runs after the panel's ordinary schema migration, including after
// restore. It does not create an alternative database or a backup format.
func (s *Store) Initialize() error {
	defaults := engine.DefaultProfile()
	row := ipmodel.Settings{ID: 1, Revision: 1, ActivitySeconds: uint32(defaults.Activity / time.Second),
		TransitionSeconds: uint32(defaults.Transition / time.Second), TrustedProxies: []netip.Prefix{}}
	return s.db.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error
}

func (s *Store) Configuration() (Configuration, error) {
	var row ipmodel.Settings
	groups := []ipmodel.GroupRule{}
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.First(&row, 1).Error; err != nil {
			return err
		}
		return tx.Order(groupColumn).Find(&groups).Error
	})
	if err != nil {
		return Configuration{}, err
	}
	proxies := append([]netip.Prefix{}, row.TrustedProxies...)
	return Configuration{Revision: row.Revision, Enabled: row.Enabled, DefaultLimit: row.DefaultLimit, ActivitySeconds: row.ActivitySeconds,
		TransitionSeconds: row.TransitionSeconds, Groups: groups, TrustedProxies: proxies}, nil
}

func (s *Store) SaveConfiguration(value Configuration) (Configuration, error) {
	if err := value.Validate(); err != nil {
		return Configuration{}, err
	}
	value.TrustedProxies = append([]netip.Prefix{}, value.TrustedProxies...)
	proxies, err := json.Marshal(value.TrustedProxies)
	if err != nil {
		return Configuration{}, err
	}
	err = s.db.Transaction(func(tx *gorm.DB) error {
		changed := tx.Model(&ipmodel.Settings{}).Where("id = 1 AND revision = ?", value.Revision).
			Updates(map[string]any{"revision": value.Revision + 1, "enabled": value.Enabled,
				"default_limit":    value.DefaultLimit,
				"activity_seconds": value.ActivitySeconds, "transition_seconds": value.TransitionSeconds,
				"trusted_proxies": string(proxies)})
		if changed.Error != nil {
			return changed.Error
		}
		if changed.RowsAffected != 1 {
			return ErrConflict
		}
		if err := tx.Session(&gorm.Session{AllowGlobalUpdate: true}).Delete(&ipmodel.GroupRule{}).Error; err != nil {
			return err
		}
		if len(value.Groups) > 0 {
			if err := tx.Create(&value.Groups).Error; err != nil {
				return err
			}
		}
		if tx.Migrator().HasTable(&model.WarpAssignment{}) {
			if err := tx.Model(&model.WarpAssignment{}).Where("cursor = 0").Update("cursor", 1).Error; err != nil {
				return err
			}
		}
		return tx.Create(&ipmodel.Event{At: time.Now().Unix(), Code: "configuration_changed"}).Error
	})
	if err != nil {
		return Configuration{}, err
	}
	value.Revision++
	return value, nil
}

// SaveClientPolicy records the override and its journal entry in the caller's
// client transaction. Repeating an unchanged policy does not create an entry.
func SaveClientPolicy(tx *gorm.DB, id uint, createdAt int64, value *ipmodel.ClientPolicy) error {
	if value == nil {
		return nil
	}
	if id == 0 {
		return ErrInvalid
	}
	event := ipmodel.Event{At: time.Now().Unix(), ClientID: id, CreatedAt: createdAt}
	var changed *gorm.DB
	if value.Limit == nil {
		event.Code = "client_limit_reset"
		changed = tx.Where("client_id = ? AND created_at = ?", id, createdAt).Delete(&ipmodel.ClientRule{})
	} else {
		event.Code = "client_limit_set"
		row := ipmodel.ClientRule{ClientID: id, CreatedAt: createdAt, Limit: *value.Limit}
		changed = tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "client_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"created_at", "limit"}),
			Where: clause.Where{Exprs: []clause.Expression{clause.Or(
				clause.Neq{Column: "created_at", Value: row.CreatedAt},
				clause.Neq{Column: "limit", Value: row.Limit},
			)}},
		}).Create(&row)
	}
	if changed.Error != nil || changed.RowsAffected == 0 {
		return changed.Error
	}
	return tx.Create(&event).Error
}

func DeleteClientPolicies(tx *gorm.DB, ids []uint) error {
	if len(ids) == 0 {
		return nil
	}
	if err := tx.Where("client_id IN ?", ids).Delete(&ipmodel.ClientRule{}).Error; err != nil {
		return err
	}
	return tx.Where("client_id IN ?", ids).Delete(&ipmodel.Excess{}).Error
}

func (s *Store) GroupNames() ([]string, error) {
	var clients []string
	if err := s.db.Table("clients").Distinct(groupColumn).Where("`group` <> ''").Pluck(groupColumn, &clients).Error; err != nil {
		return nil, err
	}
	var saved []string
	if err := s.db.Model(&ipmodel.GroupRule{}).Pluck(groupColumn, &saved).Error; err != nil {
		return nil, err
	}
	var assigned []string
	if s.db.Migrator().HasTable(&model.NodeGroup{}) {
		if err := s.db.Model(&model.NodeGroup{}).Distinct(groupColumn).Pluck(groupColumn, &assigned).Error; err != nil {
			return nil, err
		}
	}
	return uniqueGroups(clients, saved, assigned), nil
}

func uniqueGroups(groups ...[]string) []string {
	seen := map[string]bool{}
	result := []string{}
	for _, source := range groups {
		for _, name := range source {
			if !seen[name] {
				seen[name] = true
				result = append(result, name)
			}
		}
	}
	slices.Sort(result)
	return result
}

type EventFilter struct {
	ClientID      uint
	CreatedAt     *int64
	ConfirmedOnly bool
}

func (s *Store) Events(before uint64, limit int) ([]ipmodel.Event, error) {
	return s.FilteredEvents(before, limit, EventFilter{})
}

func (s *Store) FilteredEvents(before uint64, limit int, filter EventFilter) ([]ipmodel.Event, error) {
	query := s.db.Order("id DESC").Limit(min(max(limit, 1), 200))
	if before > 0 {
		query = query.Where("id < ?", before)
	}
	if filter.ClientID != 0 {
		query = query.Where("client_id = ?", filter.ClientID)
	}
	if filter.CreatedAt != nil {
		query = query.Where("created_at = ?", *filter.CreatedAt)
	}
	if filter.ConfirmedOnly {
		// Previous releases logged applied admission changes without the
		// checking field. A positive denial in such a record is historical
		// evidence, though it may not mark the beginning of an episode.
		query = query.Where("code = ? OR (code = ? AND denied > 0 AND checking IS NULL)", ipmodel.ExcessEvent, "admission_changed")
	}
	rows := []ipmodel.Event{}
	err := query.Find(&rows).Error
	return rows, err
}

func (s *Store) PruneEvents(now time.Time) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("at < ?", now.Add(-7*24*time.Hour).Unix()).Delete(&ipmodel.Event{}).Error; err != nil {
			return err
		}
		return tx.Exec("DELETE FROM ip_control_events WHERE id NOT IN (SELECT id FROM ip_control_events ORDER BY id DESC LIMIT 10000)").Error
	})
}
