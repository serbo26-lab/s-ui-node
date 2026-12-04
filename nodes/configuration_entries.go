package nodes

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodeagent"
	"github.com/gofrs/uuid/v5"
	"gorm.io/gorm"
)

type configurationIdentities struct {
	entries map[string]SpecEntry
	keys    map[string]string
	changes map[string]string
}

func saveConfigurationEntries(tx *gorm.DB, state configurationState, inbounds []interface{}) (TemplateSpec, []uint, map[string]bool, map[string]string, error) {
	spec := TemplateSpec{SchemaVersion: 1, Entries: []SpecEntry{}}
	ids, changed := []uint{}, map[string]bool{}
	plan, err := planConfigurationIdentities(tx, state, inbounds)
	if err != nil {
		return spec, ids, changed, plan.changes, err
	}
	members, err := configurationCatalog(tx, state.node.TemplateId)
	if err != nil {
		return spec, ids, changed, plan.changes, err
	}
	for _, raw := range inbounds {
		value := raw.(map[string]interface{})
		tag := value["tag"].(string)
		entry, edited, err := configurationEditedEntry(state, plan.entries[tag], value, plan.keys)
		if err != nil {
			return spec, ids, changed, plan.changes, err
		}
		if edited {
			changed[entry.Key] = true
		}
		member, exists := members[entry.Key]
		if edited || !exists {
			member, err = saveConfigurationCatalogEntry(tx, state.node, entry, member)
			if err != nil {
				return spec, ids, changed, plan.changes, err
			}
		}
		ids = append(ids, member.Id)
		spec.Entries = append(spec.Entries, entry)
	}
	return spec, ids, changed, plan.changes, nil
}

// Identities are allocated before detours are translated so newly added
// inbounds can refer to each other without relying on their array positions.
func planConfigurationIdentities(tx *gorm.DB, state configurationState, inbounds []interface{}) (configurationIdentities, error) {
	plan := configurationIdentities{map[string]SpecEntry{}, map[string]string{}, map[string]string{}}
	for _, raw := range inbounds {
		value, ok := raw.(map[string]interface{})
		if !ok {
			return plan, errors.New("invalid_node_configuration_inbound")
		}
		tag, _ := value["tag"].(string)
		if strings.TrimSpace(tag) == "" || len(tag) > 256 || plan.keys[tag] != "" {
			return plan, errors.New("node_configuration_identity_conflict")
		}
		entry, replacement, err := configurationEntryIdentity(tx, state, value)
		if err != nil {
			return plan, err
		}
		plan.entries[tag], plan.keys[tag] = entry, entry.Key
		if replacement != "" {
			plan.changes[tag] = replacement
		}
	}
	return plan, nil
}

func configurationEntryIdentity(tx *gorm.DB, state configurationState, value map[string]interface{}) (SpecEntry, string, error) {
	tag, _ := value["tag"].(string)
	protocol, _ := value["type"].(string)
	identity, existing := state.identities[tag]
	if existing {
		entry := state.entries[identity.ConnectionKey]
		if protocol != entry.Protocol {
			return entry, "", errors.New("node_connection_protocol_is_immutable")
		}
		if identity.NodeInboundID != 0 {
			return entry, "", nil
		}
		row, err := configurationInboundIdentity(tx, state.node, entry)
		return entry, serverTag(state.node.Id, row.Id), err
	}
	if strings.HasPrefix(tag, "node-") || strings.HasPrefix(tag, "entry-") {
		return SpecEntry{}, "", errors.New("node_configuration_identity_conflict")
	}
	if !nodeagent.SupportsInbound(protocol, true) {
		return SpecEntry{}, "", errors.New("unsupported node protocol")
	}
	key, err := uuid.NewV4()
	if err != nil {
		return SpecEntry{}, "", err
	}
	entry := SpecEntry{Key: key.String(), Name: tag, Protocol: protocol, Enable: true, Options: json.RawMessage(`{}`)}
	row, err := configurationInboundIdentity(tx, state.node, entry)
	return entry, serverTag(state.node.Id, row.Id), err
}

func configurationEditedEntry(state configurationState, entry SpecEntry, value map[string]interface{}, tags map[string]string) (SpecEntry, bool, error) {
	previous, exists := state.projected[entry.Key]
	if exists && reflect.DeepEqual(previous, value) {
		for _, original := range state.spec.Entries {
			if original.Key == entry.Key {
				return original, false, nil
			}
		}
	}
	entry, err := editConfigurationEntry(entry, previous, value, tags)
	return entry, true, err
}

func configurationInboundIdentity(tx *gorm.DB, node model.Node, entry SpecEntry) (model.NodeInbound, error) {
	row := model.NodeInbound{NodeId: node.Id, ConnectionKey: entry.Key, TemplateKey: entry.Key, SourceTemplateId: node.TemplateId,
		Tag: "entry-" + versionDigest([]byte(entry.Key)), Type: entry.Protocol, DisplayName: entry.Name, Enable: false, Retired: true, Options: entry.Options}
	err := tx.Create(&row).Error
	return row, err
}

func configurationCatalog(tx *gorm.DB, deploymentID uint) (map[string]model.NodeTemplate, error) {
	ids, err := catalogMembers(tx, deploymentID)
	if err != nil {
		return nil, err
	}
	result := map[string]model.NodeTemplate{}
	for _, id := range ids {
		var member model.NodeTemplate
		if err := tx.First(&member, id).Error; err != nil {
			return nil, err
		}
		spec, err := templateSpec(tx, member)
		if err != nil {
			return nil, err
		}
		if len(spec.Entries) != 1 {
			return nil, errors.New("one_inbound_per_template")
		}
		result[spec.Entries[0].Key] = member
	}
	return result, nil
}

func saveConfigurationCatalogEntry(tx *gorm.DB, node model.Node, entry SpecEntry, parent model.NodeTemplate) (model.NodeTemplate, error) {
	// Detach a shared definition once; subsequent local edits append versions
	// to that private definition instead of accumulating unused catalog copies.
	definition := model.NodeTemplate{Name: entry.Name, Kind: inboundTemplate, Scope: "private", OwnerNodeId: node.Id, ParentTemplateId: parent.Id}
	old := model.NodeTemplate{}
	if parent.Kind == inboundTemplate && parent.Scope == "private" && parent.OwnerNodeId == node.Id {
		definition, old = parent, parent
	}
	body, err := json.Marshal(map[string]interface{}{"spec": TemplateSpec{SchemaVersion: 1, Config: json.RawMessage(`{}`), Entries: []SpecEntry{entry}}, "expected_version": old.Version})
	if err == nil {
		err = saveVersionedTemplate(tx, &definition, old, body)
	}
	return definition, err
}
