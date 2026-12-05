package service

import (
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodes"
	"gorm.io/gorm"
)

func saveTLSProfileWithNodes(tx *gorm.DB, action string, profile *model.Tls) error {
	if action == "edit" {
		if err := nodes.QueueTLSProfileChange(tx, *profile); err != nil {
			return err
		}
	}
	return tx.Save(profile).Error
}

func deleteTLSProfileWithNodes(tx *gorm.DB, id uint) error {
	if err := nodes.CheckTLSProfileDeletion(tx, id); err != nil {
		return err
	}
	return tx.Where("id = ?", id).Delete(model.Tls{}).Error
}
