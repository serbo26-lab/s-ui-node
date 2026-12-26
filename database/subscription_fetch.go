package database

import (
	"slices"

	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

func subscriptionSchema() []table {
	return []table{
		{"subscription_fetches", &model.SubscriptionFetch{}, copyRows[model.SubscriptionFetch]},
		{"personal_wg_profiles", &model.PersonalWGProfile{}, copyRows[model.PersonalWGProfile]},
	}
}

// RecordSubscriptionFetch is called only after a successful GET response is
// generated. A guarded upsert keeps one timestamp per current client and format.
func RecordSubscriptionFetch(db *gorm.DB, client *model.Client, format string, at int64) error {
	if client == nil || client.Id == 0 || !slices.Contains(model.SubscriptionFormats(), format) || at <= 0 {
		return nil
	}
	return db.Exec(`INSERT INTO subscription_fetches (client_id, format, created_at, last_fetched_at)
		SELECT id, ?, created_at, ? FROM clients WHERE id = ? AND created_at = ? AND name = ?
		ON CONFLICT(client_id, format) DO UPDATE SET created_at=excluded.created_at,
		  last_fetched_at=excluded.last_fetched_at
		WHERE subscription_fetches.created_at <> excluded.created_at
		  OR subscription_fetches.last_fetched_at < excluded.last_fetched_at`,
		format, at, client.Id, client.CreatedAt, client.Name).Error
}

// Only detailed client reads use this projection. An absent format has a
// known zero timestamp; an unavailable history is left nil.
func HydrateSubscriptionFetches(db *gorm.DB, clients []model.Client) error {
	if len(clients) == 0 {
		return nil
	}
	ids := make([]uint, 0, len(clients))
	for _, client := range clients {
		ids = append(ids, client.Id)
	}
	var rows []model.SubscriptionFetch
	if err := db.Where("client_id IN ?", ids).Find(&rows).Error; err != nil {
		return err
	}
	byID := map[uint][]model.SubscriptionFetch{}
	for _, row := range rows {
		byID[row.ClientID] = append(byID[row.ClientID], row)
	}
	for i := range clients {
		client := &clients[i]
		fetches := map[string]int64{}
		for _, format := range model.SubscriptionFormats() {
			fetches[format] = 0
		}
		for _, row := range byID[client.Id] {
			if _, valid := fetches[row.Format]; valid && row.CreatedAt == client.CreatedAt {
				fetches[row.Format] = row.LastFetchedAt
			}
		}
		client.SubscriptionFetches = fetches
	}
	return nil
}

func DeleteSubscriptionFetches(tx *gorm.DB, ids []uint) error {
	if len(ids) == 0 {
		return nil
	}
	return tx.Where("client_id IN ?", ids).Delete(&model.SubscriptionFetch{}).Error
}
