package nodes

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
)

const configurationCertificatePath = "/tls/certificate_binding"
const configurationSNIPath = "/tls/server_name"

func editConfigurationEntry(entry SpecEntry, previous, submitted map[string]interface{}, tags map[string]string) (SpecEntry, error) {
	body, _ := json.Marshal(submitted)
	options, _ := objectJSON(body)
	delete(options, "type")
	delete(options, "tag")
	if err := validateManagedConfiguration(previous, options, ""); err != nil {
		return entry, err
	}
	if previous != nil && entry.TLSProfileID != 0 && !sameConfigurationOption(previous, options, "/tls") {
		entry.TLSProfileID = 0
	}
	sources, err := configurationEditedSources(entry, previous, options)
	if err != nil {
		return entry, err
	}
	if detour, ok := options["detour"].(string); ok && detour != "" {
		key := tags[detour]
		if key == "" {
			return entry, errNodeDetour
		}
		options["detour"] = key
	}
	if secretLiteral(options) || containsManagedConfiguration(options) {
		return entry, errors.New("node_configuration_access_managed")
	}
	entry.Options, entry.Sources = nil, sources
	entry.Options, _ = json.Marshal(options)
	return entry, nil
}

func configurationEditedSources(entry SpecEntry, previous, options map[string]interface{}) (map[string]ValueSource, error) {
	sources := map[string]ValueSource{}
	binding, certificate := entry.Sources[configurationCertificatePath]
	if certificate && binding.Kind == "node_certificate" {
		if err := configurationCertificate(entry, previous, options); err != nil {
			return nil, err
		}
	}
	for path, source := range entry.Sources {
		keep, err := retainConfigurationSource(path, source, previous, options)
		if err != nil {
			return nil, err
		}
		if keep {
			sources[path] = source
		}
	}
	return sources, nil
}

func retainConfigurationSource(path string, source ValueSource, previous, options map[string]interface{}) (bool, error) {
	if configurationSourceDisabled(path, options) {
		if protectedConfigurationSource(path, source) {
			return false, setOption(options, path, nil, true)
		}
		return false, nil
	}
	if source.Kind == "node_certificate" && path == configurationCertificatePath {
		return true, nil
	}
	if sameConfigurationOption(previous, options, path) {
		return true, setOption(options, path, nil, true)
	}
	if protectedConfigurationSource(path, source) {
		return false, managedConfigurationError(path)
	}
	return false, nil
}

func configurationCertificate(entry SpecEntry, previous, options map[string]interface{}) error {
	if configurationSourceDisabled(configurationCertificatePath, options) {
		for _, field := range []string{"/tls/certificate_path", "/tls/key_path"} {
			if value, exists := configurationOption(options, field); exists {
				previousValue, previousExists := configurationOption(previous, field)
				if !previousExists || !reflect.DeepEqual(value, previousValue) {
					return managedConfigurationError(field)
				}
			}
			if err := setOption(options, field, nil, true); err != nil {
				return err
			}
		}
		return nil
	}
	return preserveConfigurationCertificate(entry, previous, options)
}

func preserveConfigurationCertificate(entry SpecEntry, previous, options map[string]interface{}) error {
	for _, field := range []string{"/tls/certificate_path", "/tls/key_path"} {
		if !sameConfigurationOption(previous, options, field) {
			return managedConfigurationError(field)
		}
		if err := setOption(options, field, nil, true); err != nil {
			return err
		}
	}
	authored, err := objectJSON(entry.Options)
	if err != nil {
		return err
	}
	_, manual := configurationOption(authored, configurationSNIPath)
	_, bound := entry.Sources[configurationSNIPath]
	if !manual && !bound && sameConfigurationOption(previous, options, configurationSNIPath) {
		return setOption(options, configurationSNIPath, nil, true)
	}
	return nil
}

func validateManagedConfiguration(previous, current interface{}, path string) error {
	root, _ := current.(map[string]interface{})
	return validateManagedConfigurationValue(previous, current, path, root)
}

func configurationSourceDisabled(path string, options map[string]interface{}) bool {
	if path == "/tls" || strings.HasPrefix(path, "/tls/") {
		tls, _ := options["tls"].(map[string]interface{})
		if tls["enabled"] != true {
			return true
		}
		reality, _ := tls["reality"].(map[string]interface{})
		if path == configurationCertificatePath {
			return reality["enabled"] == true
		}
		return strings.HasPrefix(path, "/tls/reality/") && reality["enabled"] != true
	}
	if strings.HasPrefix(path, "/obfs/") {
		obfs, _ := options["obfs"].(map[string]interface{})
		return obfs == nil
	}
	return false
}

func validateManagedConfigurationValue(previous, current interface{}, path string, root map[string]interface{}) error {
	if previous == configurationManaged {
		if current == nil && configurationSourceDisabled(path, root) {
			return nil
		}
		if current != configurationManaged {
			return managedConfigurationError(path)
		}
		return nil
	}
	switch old := previous.(type) {
	case map[string]interface{}:
		next, _ := current.(map[string]interface{})
		return validateManagedConfigurationMap(old, next, path, root)
	case []interface{}:
		next, _ := current.([]interface{})
		return validateManagedConfigurationSlice(old, next, path, root)
	}
	return nil
}

func validateManagedConfigurationMap(previous, current map[string]interface{}, path string, root map[string]interface{}) error {
	for key, item := range previous {
		if err := validateManagedConfigurationValue(item, current[key], path+"/"+escapeConfigurationPointer(key), root); err != nil {
			return err
		}
	}
	return nil
}

func validateManagedConfigurationSlice(previous, current []interface{}, path string, root map[string]interface{}) error {
	for i, item := range previous {
		var candidate interface{}
		if i < len(current) {
			candidate = current[i]
		}
		if err := validateManagedConfigurationValue(item, candidate, fmt.Sprintf("%s/%d", path, i), root); err != nil {
			return err
		}
	}
	return nil
}

func containsManagedConfiguration(value interface{}) bool {
	if value == configurationManaged {
		return true
	}
	switch v := value.(type) {
	case map[string]interface{}:
		for _, child := range v {
			if containsManagedConfiguration(child) {
				return true
			}
		}
	case []interface{}:
		for _, child := range v {
			if containsManagedConfiguration(child) {
				return true
			}
		}
	}
	return false
}

func escapeConfigurationPointer(key string) string {
	return strings.ReplaceAll(strings.ReplaceAll(key, "~", "~0"), "/", "~1")
}

// Only fields that refer to inbound tags are rewritten. Arbitrary strings,
// outbound tags and unknown schema fields are retained byte-for-value.
func remapConfigurationReferences(config map[string]interface{}, changes map[string]string) {
	remapConfigurationTree(config["route"], changes)
	remapConfigurationTree(config["dns"], changes)
}

func remapConfigurationTree(value interface{}, changes map[string]string) {
	switch values := value.(type) {
	case map[string]interface{}:
		for key, child := range values {
			if key == "inbound" {
				values[key] = remapConfigurationTags(child, changes)
			} else {
				remapConfigurationTree(child, changes)
			}
		}
	case []interface{}:
		for _, child := range values {
			remapConfigurationTree(child, changes)
		}
	}
}

func remapConfigurationTags(value interface{}, changes map[string]string) interface{} {
	switch tags := value.(type) {
	case string:
		if replacement := changes[tags]; replacement != "" {
			return replacement
		}
	case []interface{}:
		for i, item := range tags {
			if tag, ok := item.(string); ok && changes[tag] != "" {
				tags[i] = changes[tag]
			}
		}
	}
	return value
}
