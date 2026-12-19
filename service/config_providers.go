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

func storedProviders(tx *gorm.DB) (providerList, error) {
	var list providerList
	current, err := storedConfig(tx)
	if err != nil {
		return list, err
	}
	err = json.Unmarshal([]byte(current), &list)
	return list, err
}

// The config may have dropped the tag since this TLS form opened. Keep
// unrelated edits to a legacy profile possible, but never add a broken link.
func checkTLSProvider(tx *gorm.DB, action string, profile model.Tls) error {
	var server struct {
		Provider string `json:"certificate_provider"`
	}
	if json.Unmarshal(profile.Server, &server) != nil || server.Provider == "" {
		// No tag reference (including legacy inline provider objects).
		return nil
	}
	if action == "edit" {
		var unchanged int64
		if err := tx.Model(&model.Tls{}).Where("id = ?", profile.Id).
			Where("json_extract(CAST(server AS TEXT), '$.certificate_provider') = ?", server.Provider).
			Count(&unchanged).Error; err != nil {
			return err
		}
		if unchanged != 0 {
			return nil
		}
	}
	list, err := storedProviders(tx)
	if err != nil {
		return err
	}
	for _, provider := range list.Providers {
		if provider.Tag == server.Provider {
			return nil
		}
	}
	return ErrResourceConflict
}

// A TLS edit does not alter ConfigStamp. Check references under the same
// write lock as the config update. Only lost tags matter: pre-existing
// dangling references must not block unrelated config edits.
func checkProviderReferences(tx *gorm.DB, config json.RawMessage) error {
	before, err := storedProviders(tx)
	if err != nil || len(before.Providers) == 0 {
		return err
	}
	var after providerList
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
