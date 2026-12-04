package nodes

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodeagent"
	"gorm.io/gorm"
)

const configurationManaged = "[managed]"

type ConfigurationIdentity struct {
	Tag           string `json:"tag"`
	NodeInboundID uint   `json:"node_inbound_id"`
	ConnectionKey string `json:"connection_key"`
	Name          string `json:"name"`
	Enable        bool   `json:"enable"`
}

// NodeConfiguration is an authoring projection, never a compiled payload or a
// second source of configuration. The identities sit outside native JSON.
type NodeConfiguration struct {
	NodeID                 uint                    `json:"node_id"`
	SettingsVersion        uint64                  `json:"settings_version"`
	TemplateTargetVersion  uint64                  `json:"template_target_version"`
	ManagementGeneration   uint64                  `json:"management_generation"`
	AuthoringDigest        string                  `json:"authoring_digest"`
	Epoch                  string                  `json:"epoch"`
	DesiredSpecRevision    uint64                  `json:"desired_spec_revision"`
	DesiredSpecDigest      string                  `json:"desired_spec_digest"`
	AppliedSettingsVersion uint64                  `json:"applied_settings_version"`
	AppliedTemplateVersion uint64                  `json:"applied_template_version"`
	AppliedSpecRevision    uint64                  `json:"applied_spec_revision"`
	AppliedSpecDigest      string                  `json:"applied_spec_digest"`
	InboundIdentities      []ConfigurationIdentity `json:"inbound_identities"`
	UnresolvedFields       []string                `json:"unresolved_fields"`
	Config                 json.RawMessage         `json:"config"`
}

type configurationState struct {
	node       model.Node
	spec       TemplateSpec
	entries    map[string]SpecEntry
	projected  map[string]map[string]interface{}
	identities map[string]ConfigurationIdentity
	view       NodeConfiguration
}

func ReadConfiguration(id uint) (NodeConfiguration, error) {
	var view NodeConfiguration
	err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		state, err := readConfiguration(tx, id)
		if err == nil {
			view = state.view
		}
		return err
	})
	return view, err
}

func readConfiguration(tx *gorm.DB, id uint) (configurationState, error) {
	state := configurationState{entries: map[string]SpecEntry{}, projected: map[string]map[string]interface{}{}, identities: map[string]ConfigurationIdentity{}}
	if err := tx.First(&state.node, id).Error; err != nil {
		return state, err
	}
	if !managedNodeModel(state.node) {
		return state, errors.New("unsupported_node_model")
	}
	var err error
	state.spec, err = liveVersion(tx, state.node)
	if err != nil {
		return state, err
	}
	ctx, err := configurationResolveContext(tx, state.node)
	if err != nil {
		return state, err
	}
	var rows []model.NodeInbound
	if err := tx.Where(whereNodeID, id).Find(&rows).Error; err != nil {
		return state, err
	}
	var stored []model.NodeOverride
	if err := tx.Where("node_id = ? AND archived = ?", id, false).Order("connection_key,path").Find(&stored).Error; err != nil {
		return state, err
	}
	view := NodeConfiguration{NodeID: id, SettingsVersion: state.node.SettingsVersion, TemplateTargetVersion: state.node.TemplateTargetVersion,
		ManagementGeneration: state.node.ManagementGeneration, Epoch: state.node.ControlEpoch,
		InboundIdentities: []ConfigurationIdentity{}, UnresolvedFields: []string{}}
	configurationRevisions(&view, state.node)
	tags, err := configurationIdentityTags(&state, rows, &view)
	if err != nil {
		return state, err
	}
	if err := projectConfiguration(tx, &state, stored, ctx, tags, &view); err != nil {
		return state, err
	}
	state.view = view
	return state, nil
}

func configurationResolveContext(tx *gorm.DB, node model.Node) (ResolveContext, error) {
	ctx := ResolveContext{Website: node.Website, Parameters: map[string]json.RawMessage{}, Generated: map[string]json.RawMessage{}}
	for key, value := range map[string]interface{}{"node_address": node.LinkAddress, "node_name": node.Name, "node_id": node.Id} {
		ctx.Parameters[key], _ = json.Marshal(value)
	}
	materializedPrimaryDomain(tx, node, &ctx)
	_, err := materializedResourceContext(tx, node, &ctx)
	return ctx, err
}

func configurationIdentityTags(state *configurationState, rows []model.NodeInbound, view *NodeConfiguration) (map[string]string, error) {
	byKey, err := materializedEntryIndex(rows)
	if err != nil {
		return nil, err
	}
	tags := map[string]string{}
	for _, entry := range state.spec.Entries {
		row := byKey[entry.Key]
		tag := "entry-" + versionDigest([]byte(entry.Key))
		if row.Id != 0 {
			tag = serverTag(state.node.Id, row.Id)
		}
		identity := ConfigurationIdentity{Tag: tag, NodeInboundID: row.Id, ConnectionKey: entry.Key, Name: entry.Name, Enable: entry.Enable}
		state.identities[tag], tags[entry.Key] = identity, tag
		view.InboundIdentities = append(view.InboundIdentities, identity)
	}
	return tags, nil
}

func projectConfiguration(tx *gorm.DB, state *configurationState, stored []model.NodeOverride, ctx ResolveContext, tags map[string]string, view *NodeConfiguration) error {
	inbounds := make([]interface{}, 0, len(state.spec.Entries))
	for _, original := range state.spec.Entries {
		entry, options, unresolved, err := projectConfigurationEntry(tx, state.node.Id, original, stored, ctx, tags)
		if err != nil {
			return err
		}
		state.entries[entry.Key], state.projected[entry.Key] = entry, options
		view.UnresolvedFields = append(view.UnresolvedFields, unresolved...)
		inbounds = append(inbounds, options)
	}
	config, err := objectJSON(state.spec.Config)
	if err != nil {
		return err
	}
	delete(config, "node_website")
	config["inbounds"] = inbounds
	view.Config, err = json.Marshal(config)
	if err != nil {
		return err
	}
	return finishConfigurationProjection(view)
}

func finishConfigurationProjection(view *NodeConfiguration) error {
	// Resource readiness and generated public values can change between node
	// setting revisions. Fence the actual projection so an old resolved value
	// cannot be mistaken for an intentional manual override.
	projection, err := json.Marshal(struct {
		Config     json.RawMessage         `json:"config"`
		Identities []ConfigurationIdentity `json:"identities"`
		Unresolved []string                `json:"unresolved"`
	}{view.Config, view.InboundIdentities, view.UnresolvedFields})
	if err != nil {
		return err
	}
	view.AuthoringDigest = versionDigest(projection)
	if configurationResourcesPending(*view) {
		view.DesiredSpecRevision, view.DesiredSpecDigest = 0, ""
	}
	return nil
}

func projectConfigurationEntry(tx *gorm.DB, id uint, original SpecEntry, stored []model.NodeOverride, ctx ResolveContext, tags map[string]string) (SpecEntry, map[string]interface{}, []string, error) {
	entry, err := configurationEntry(tx, original, stored)
	if err != nil {
		return entry, nil, nil, err
	}
	options, err := objectJSON(entry.Options)
	if err != nil {
		return entry, nil, nil, err
	}
	paths := make([]string, 0, len(entry.Sources))
	for path := range entry.Sources {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	unresolved := []string{}
	for _, path := range paths {
		resolved, err := projectConfigurationField(tx, id, entry.Key, path, entry.Sources[path], ctx, options)
		if err != nil {
			return entry, nil, nil, err
		}
		if !resolved {
			unresolved = append(unresolved, tags[entry.Key]+path)
		}
	}
	redactConfiguration(options)
	if detour, ok := options["detour"].(string); ok && detour != "" {
		if tags[detour] == "" {
			return entry, nil, nil, errNodeDetour
		}
		options["detour"] = tags[detour]
	}
	options["type"], options["tag"] = entry.Protocol, tags[entry.Key]
	return entry, options, unresolved, nil
}

func projectConfigurationField(tx *gorm.DB, id uint, key, path string, source ValueSource, ctx ResolveContext, options map[string]interface{}) (bool, error) {
	if source.Kind == "node_generated" {
		value, err := loadGeneratedValue(tx, id, key, source.Purpose)
		if err == nil {
			ctx.Generated[key+"/"+source.Purpose] = value
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return false, err
		}
	}
	value, err := resolveSource(key, path, source, ctx)
	binding := source.Kind == "node_certificate" && path == "/tls/certificate_binding"
	if err != nil {
		if binding {
			return false, nil
		}
		if protectedConfigurationSource(path, source) {
			return false, setOption(options, path, configurationManaged, false)
		}
		return false, setOption(options, path, nil, true)
	}
	if binding {
		applyCertificateFields(options, value)
		return true, nil
	}
	return true, setOption(options, path, value, false)
}

func configurationResourcesPending(view NodeConfiguration) bool {
	for _, identity := range view.InboundIdentities {
		if !identity.Enable {
			continue
		}
		for _, field := range view.UnresolvedFields {
			if strings.HasPrefix(field, identity.Tag+"/") {
				return true
			}
		}
	}
	return false
}

func configurationRevisions(view *NodeConfiguration, node model.Node) {
	var desired, applied Snapshot
	if json.Unmarshal(node.DesiredSnapshot, &desired) == nil && desired.TemplateId == node.TemplateId && desired.TemplateVersion == node.TemplateTargetVersion && desired.SettingsVersion == node.SettingsVersion {
		spec := nodeagent.Structure{NodeID: uint64(node.Id), Epoch: node.ControlEpoch, Revision: desired.Deployment.Revision, Config: desired.Deployment.Config}
		view.DesiredSpecRevision, view.DesiredSpecDigest = spec.Revision, spec.Digest()
	}
	if json.Unmarshal(node.AppliedSnapshot, &applied) == nil {
		spec := nodeagent.Structure{NodeID: uint64(node.Id), Epoch: node.ControlEpoch, Revision: applied.Deployment.Revision, Config: applied.Deployment.Config}
		view.AppliedSettingsVersion, view.AppliedTemplateVersion = applied.SettingsVersion, applied.TemplateVersion
		view.AppliedSpecRevision, view.AppliedSpecDigest = spec.Revision, spec.Digest()
	}
}

// Fold sources and removals, not their resolved values. This makes a private
// authoring copy safe to save without freezing generated keys or certificates.
func configurationEntry(tx *gorm.DB, original SpecEntry, stored []model.NodeOverride) (SpecEntry, error) {
	body, _ := json.Marshal(original)
	var entry SpecEntry
	_ = json.Unmarshal(body, &entry)
	profile := entry.TLSProfileID != 0
	if profile {
		if err := applyTLSProfile(tx, &entry); err != nil {
			return entry, err
		}
	}
	var overrides []SpecOverride
	for _, row := range stored {
		if row.ConnectionKey != entry.Key || (profile && (row.Path == "/tls" || strings.HasPrefix(row.Path, "/tls/"))) {
			continue
		}
		var source ValueSource
		if err := decodeJSON(row.Source, &source, true); err != nil {
			return entry, err
		}
		overrides = append(overrides, SpecOverride{ConnectionKey: entry.Key, Path: row.Path, Operation: row.Operation, Source: source})
	}
	if _, err := validateSpecOverrides(TemplateSpec{Entries: []SpecEntry{entry}}, overrides); err != nil {
		return entry, err
	}
	sources, removals := resolvedEntrySources(entry.Sources, overrides)
	options, err := objectJSON(entry.Options)
	if err != nil {
		return entry, err
	}
	for _, path := range removals {
		if err := setOption(options, path, nil, true); err != nil {
			return entry, err
		}
	}
	entry.Sources, entry.Options = sources, nil
	entry.Options, err = json.Marshal(options)
	return entry, err
}

func protectedConfigurationSource(path string, source ValueSource) bool {
	if source.Kind == "node_certificate" {
		return true
	}
	return source.Kind == "node_generated" && source.Purpose != "listen_port" && source.Purpose != "reality_short_id"
}

func redactConfiguration(value interface{}) {
	switch v := value.(type) {
	case map[string]interface{}:
		delete(v, "users")
		for key, child := range v {
			switch key {
			case "password", "uuid", "psk", "private_key", "key", "certificate", "api_token", "api_key", "token":
				v[key] = configurationManaged
			default:
				redactConfiguration(child)
			}
		}
	case []interface{}:
		for _, child := range v {
			redactConfiguration(child)
		}
	}
}

func configurationOption(value map[string]interface{}, path string) (interface{}, bool) {
	parts, err := sourcePath(path)
	if err != nil {
		return nil, false
	}
	var item interface{} = value
	for _, part := range parts {
		parent, ok := item.(map[string]interface{})
		if !ok {
			return nil, false
		}
		item, ok = parent[part]
		if !ok {
			return nil, false
		}
	}
	return item, true
}

func sameConfigurationOption(a, b map[string]interface{}, path string) bool {
	x, existsX := configurationOption(a, path)
	y, existsY := configurationOption(b, path)
	return existsX == existsY && reflect.DeepEqual(x, y)
}

func managedConfigurationError(path string) error {
	return fmt.Errorf("node_configuration_managed_field: %s", path)
}
