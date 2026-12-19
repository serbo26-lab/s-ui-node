package service

import (
	"encoding/json"

	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

type providerList struct {
	Providers []struct {
		Tag string `json:"tag"`
	} `json:"certificate_providers"`
}

// A TLS edit does not alter ConfigStamp. Check references under the same
// write lock as the config update. Only lost tags matter: pre-existing
// dangling references must not block unrelated config edits.
func checkProviderReferences(tx *gorm.DB, config json.RawMessage) error {
	current, err := storedConfig(tx)
	if err != nil {
		return err
	}
	var before, after providerList
	if err := json.Unmarshal([]byte(current), &before); err != nil {
		return err
	}
	if len(before.Providers) == 0 {
		return nil
	}
	if err := json.Unmarshal(config, &after); err != nil {
		return err
	}
	kept := make(map[string]bool)
	for _, provider := range after.Providers {
		kept[provider.Tag] = true
	}
	var removed []string
	for _, provider := range before.Providers {
		if provider.Tag != "" && !kept[provider.Tag] {
			removed = append(removed, provider.Tag)
		}
	}
	if len(removed) == 0 {
		return nil
	}
	var count int64
	if err := tx.Model(&model.Tls{}).
		Where("json_extract(CAST(server AS TEXT), '$.certificate_provider') IN ?", removed).
		Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return ErrResourceConflict
	}
	return nil
}
