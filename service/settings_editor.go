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
			base[key] = settingStamp(key, value, settings)
		}
	}
	return base
}

var filterDependencies = [...]string{
	warp.ShadowrocketChainSetting, warp.ShadowrocketWarpOnlyChainSetting, "subShadowrocketConf",
}

// A filter can be approved in the same patch as a route edit. Bind its
// stamp to the pre-edit route snapshot, including on a filter-only save.
// Stamps for existing keys stay independent and backwards compatible.
func settingStamp(key, value string, settings map[string]string) string {
	if key != ShadowrocketFilterSetting {
		return ConfigStamp(value)
	}
	fields := []string{value}
	custom := false
	for _, dependency := range filterDependencies {
		raw, ok := settings[dependency]
		if !ok {
			raw = defaultValueMap[dependency]
		}
		fields = append(fields, raw)
		custom = custom || raw != defaultValueMap[dependency]
	}
	if !custom {
		return ConfigStamp(value)
	}
	encoded, _ := json.Marshal(fields)
	return ConfigStamp(string(encoded))
}

func editableSetting(key string) bool {
	_, known := defaultValueMap[key]
	return key == warp.ChainSetting || (known && !protectedSettings[key])
}

func (s *ConfigService) SaveEditorSettings(data json.RawMessage, base, actor, hostname string) ([]string, error) {
	var versions map[string]string
	if json.Unmarshal([]byte(base), &versions) != nil || len(versions) == 0 || checkShadowrocketKeys([]byte(base)) != nil {
		return nil, ErrSettingsChanged
	}
	return s.save(configSave{
		object: "settings", action: "set", data: data, settingsBase: versions,
		actor: actor, hostname: hostname,
	}, nil)
}

// Legacy whole-form saves can echo the new field unchanged but never
// install or release a conditional route without its stamp.
func checkLegacyField(tx *gorm.DB, patch map[string]string, key string) error {
	value, present := patch[key]
	if !present {
		return nil
	}
	var stored []string
	if err := tx.Model(&model.Setting{}).Where("key = ?", key).Limit(2).Pluck("value", &stored).Error; err != nil {
		return err
	}
	if len(stored) == 0 {
		stored = []string{defaultValueMap[key]}
	}
	if len(stored) != 1 || value != stored[0] {
		return ErrSettingsChanged
	}
	return nil
}

// Use the save transaction, including for the separately stored WARP chains.
// A stale field must reject the entire patch before any side effects.
func (r configSave) checkSettingsBase(tx *gorm.DB) error {
	var patch map[string]string
	if err := json.Unmarshal(r.data, &patch); err != nil {
		if r.settingsBase != nil {
			return ErrSettingsChanged
		}
		return err
	}
	if r.settingsBase == nil {
		if err := checkLegacyField(tx, patch, warp.ShadowrocketWarpOnlyChainSetting); err != nil {
			return err
		}
		return checkLegacyField(tx, patch, ShadowrocketFilterSetting)
	}
	if len(patch) != len(r.settingsBase) {
		return ErrSettingsChanged
	}
	current, err := currentSettings(tx, patch, r.settingsBase)
	if err != nil {
		return err
	}
	for key := range patch {
		if r.settingsBase[key] != settingStamp(key, current[key], current) {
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
	if _, ok := patch[ShadowrocketFilterSetting]; ok {
		keys = append(keys, filterDependencies[:]...)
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

func redactSubscriptionSettings(data json.RawMessage) json.RawMessage {
	var patch map[string]string
	if json.Unmarshal(data, &patch) != nil {
		return nil
	}
	_, rules := patch["subShadowrocketConf"]
	_, filter := patch[ShadowrocketFilterSetting]
	_, happ := patch[HappRoutingSetting]
	if !rules && !filter && !happ {
		return data
	}
	delete(patch, HappRoutingSetting)
	delete(patch, "subShadowrocketConf")
	delete(patch, ShadowrocketFilterSetting)
	filtered, _ := json.Marshal(patch)
	return filtered
}
