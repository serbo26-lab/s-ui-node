package service

import (
	"encoding/json"
	"errors"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/warp"
	"gorm.io/gorm"
)

var ErrSettingsChanged = errors.New("settings changed since the form was opened")

// SettingsBase stamps only the public settings already returned by the form.
// The browser can compare individual fields without sending old values back.
func SettingsBase(settings map[string]string) map[string]string {
	base := make(map[string]string, len(settings))
	for key, value := range settings {
		if editableSetting(key) {
			base[key] = ConfigStamp(value)
		}
	}
	return base
}

func editableSetting(key string) bool {
	_, known := defaultValueMap[key]
	return key == warp.ChainSetting || (known && !protectedSettings[key])
}

func (s *ConfigService) SaveEditorSettings(data json.RawMessage, base, actor, hostname string) ([]string, error) {
	var versions map[string]string
	if json.Unmarshal([]byte(base), &versions) != nil || len(versions) == 0 {
		return nil, ErrSettingsChanged
	}
	return s.save(configSave{
		object: "settings", action: "set", data: data, settingsBase: versions,
		actor: actor, hostname: hostname,
	}, nil)
}

// Use the save transaction, including for the separately stored WARP chains.
// A stale field must reject the entire patch before any side effects.
func (r configSave) checkSettingsBase(tx *gorm.DB) error {
	if r.settingsBase == nil {
		return nil
	}
	var patch map[string]string
	if json.Unmarshal(r.data, &patch) != nil || len(patch) != len(r.settingsBase) {
		return ErrSettingsChanged
	}
	current, err := currentSettings(tx, patch, r.settingsBase)
	if err != nil {
		return err
	}
	for key, value := range current {
		if r.settingsBase[key] != ConfigStamp(value) {
			return ErrSettingsChanged
		}
	}
	return nil
}

func currentSettings(tx *gorm.DB, patch, base map[string]string) (map[string]string, error) {
	current := make(map[string]string, len(patch))
	keys := make([]string, 0, len(patch))
	for key := range patch {
		if !editableSetting(key) || base[key] == "" {
			return nil, ErrSettingsChanged
		}
		keys = append(keys, key)
		current[key] = defaultValueMap[key]
	}
	var rows []model.Setting
	if err := tx.Where("key IN ?", keys).Order("id").Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		current[row.Key] = row.Value
	}
	if _, ok := patch[warp.ChainSetting]; ok {
		chains, err := warp.ChainSettings(tx)
		if err != nil {
			return nil, err
		}
		current[warp.ChainSetting] = chains
	}
	return current, nil
}
