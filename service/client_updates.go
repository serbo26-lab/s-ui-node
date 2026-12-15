package service

import (
	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

// Updating existing clients must never use slice Save: GORM implements that as
// INSERT ... ON CONFLICT, which also runs SQLite's INSERT identity guards. Keep
// actual replacement forbidden and preserve all explicit false/zero fields.
func updateExistingClients(tx *gorm.DB, clients []*model.Client) error {
	return tx.Transaction(func(update *gorm.DB) error {
		for _, client := range clients {
			if client == nil || client.Id == 0 {
				return gorm.ErrRecordNotFound
			}
			result := update.Model(&model.Client{}).Where("id=?", client.Id).Select("*").Omit("id").Updates(client)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return gorm.ErrRecordNotFound
			}
		}
		return nil
	})
}
