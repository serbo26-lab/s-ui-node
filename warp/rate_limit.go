package warp

import (
	"errors"
	"time"

	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrRateLimited = errors.New("warp_rate_limited")

type RateLimitError struct {
	Until time.Time
}

func (e *RateLimitError) Error() string { return ErrRateLimited.Error() }
func (e *RateLimitError) Unwrap() error { return ErrRateLimited }

func retryDeadline(err error) time.Time {
	until := time.Now().Add(time.Minute)
	var limited *RateLimitError
	if errors.As(err, &limited) && limited.Until.After(time.Now()) {
		until = limited.Until
	}
	return until
}

func providerBackoff(db *gorm.DB) error {
	var state model.WarpProviderState
	if err := db.Where("id = 1").Find(&state).Error; err != nil {
		return err
	}
	until := time.UnixMilli(state.RetryAfter)
	if until.After(time.Now()) {
		return &RateLimitError{Until: until}
	}
	return nil
}

func saveProviderBackoff(tx *gorm.DB, until time.Time) error {
	state := model.WarpProviderState{ID: 1, RetryAfter: until.UnixMilli()}
	return tx.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "id"}},
		DoUpdates: clause.Assignments(map[string]any{
			"retry_after": gorm.Expr("MAX(retry_after, ?)", state.RetryAfter),
		}),
	}).Create(&state).Error
}
