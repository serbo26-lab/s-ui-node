package warp

import (
	"errors"
	"slices"

	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

var ErrRetryChanged = errors.New("warp_retry_changed")

// RetrySlot contains only the status fields used by the confirmation dialog.
type RetrySlot struct {
	Number    uint   `json:"number"`
	Uncertain bool   `json:"uncertain"`
	Revision  string `json:"revision,omitempty"`
}

// RetryIfCurrent checks the entire failure list for this client and profile.
// Another tab can turn a known rejection into an unanswered POST in the
// interval between reading the card and submitting the retry.
func RetryIfCurrent(db *gorm.DB, clientID, profileID uint, plan []RetrySlot) error {
	if len(plan) == 0 {
		return ErrRetryChanged
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		owner := tx.Model(&model.Client{}).Select("created_at").Where("id = ?", clientID)
		var rows []model.WarpRegistration
		if err := tx.Where(byPair, clientID, profileID).Where("owner_created = (?)", owner).
			Order("number").Find(&rows).Error; err != nil {
			return err
		}
		var current []RetrySlot
		for _, row := range rows {
			if row.Error == removedSlot || row.Error == replaceSlot || row.Action != "" {
				continue
			}
			if entry := registrationSummary(row); entry.Error != "" {
				current = append(current, RetrySlot{Number: entry.Number, Uncertain: entry.Uncertain, Revision: entry.Revision})
			}
		}
		if !slices.Equal(current, plan) {
			return ErrRetryChanged
		}
		return enqueue(tx, clientID, profileID, queueRetry)
	})
	if err == nil {
		Notify()
	}
	return err
}
