package service

import (
	"github.com/alireza0/s-ui/util/common"
	"gorm.io/gorm"
)

// Check identity in the save transaction, before touching a running listener,
// queueing a certificate change or asking an endpoint provider to register.
// A stale edit must never recreate a deleted object via GORM's upsert.
func checkObjectIdentity(tx *gorm.DB, table any, action string, id uint, tag *string) error {
	var count int64
	if id != 0 {
		if err := tx.Model(table).Where("id = ?", id).Count(&count).Error; err != nil {
			return err
		}
	}
	if action == "edit" && count == 0 {
		return gorm.ErrRecordNotFound
	}
	if action == "new" && count != 0 {
		return common.NewError("object ID already exists")
	}
	if tag == nil {
		return nil
	}
	if err := tx.Model(table).Where("tag = ? AND id <> ?", *tag, id).Count(&count).Error; err != nil {
		return err
	}
	if count != 0 {
		return common.NewError("tag already exists")
	}
	return nil
}
