package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodewebsite"
	"golang.org/x/crypto/ssh"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const portInspectionTimeout = 20 * time.Second

var (
	errListenerOccupied     = errors.New("node_listener_port_occupied")
	errListenerReserved     = errors.New("node_listener_port_reserved")
	errAutoPortsExhausted   = errors.New("node_port_allocation_exhausted")
	errPortInspection       = errors.New("node_port_inspection_failed")
	errListenerDraftChanged = errors.New("listener_draft_changed")
)

type listenerSocket struct {
	Network string `json:"network"`
	Port    int    `json:"port"`
}

type listenerRequest struct {
	Key            string
	listenerSocket // Zero port means a new automatic assignment.
	Automatic      bool
	SharedMode     string
	RealityAuth    []string
}

var automaticListenerPorts = func() []int {
	ports := []int{443}
	for port := 8443; port <= 65535; port += 1000 {
		ports = append(ports, port)
	}
	return ports
}()

type listenerTransport struct {
	Type string `json:"type"`
}

func listenerNetwork(protocol string, transport listenerTransport, network ...string) string {
	if protocol == "tuic" || protocol == "hysteria2" || protocol == "hysteria" || transport.Type == "quic" {
		return "udp"
	}
	if protocol == "shadowsocks" || protocol == "naive" {
		if len(network) > 0 && (network[0] == "udp" || network[0] == "tcp") {
			return network[0]
		}
		return "both"
	}
	return "tcp"
}

func expandSocket(socket listenerSocket) []listenerSocket {
	if socket.Network == "both" {
		return []listenerSocket{{Network: "tcp", Port: socket.Port}, {Network: "udp", Port: socket.Port}}
	}
	return []listenerSocket{socket}
}

func listenerRequests(tx *gorm.DB, node model.Node, spec TemplateSpec, overrides map[string][]SpecOverride) ([]listenerRequest, error) {
	var requests []listenerRequest
	for _, entry := range spec.Entries {
		if !entry.Enable {
			continue
		}
		var options listenerOptions
		if err := json.Unmarshal(entry.Options, &options); err != nil {
			return nil, err
		}
		sources := listenerEntrySources(entry, options)
		if err := sources.applyOverrides(&options, overrides[entry.Key]); err != nil {
			return nil, err
		}
		if err := sources.applyTransport(&options); err != nil {
			return nil, err
		}
		request := listenerRequest{Key: entry.Key, listenerSocket: listenerSocket{Network: listenerNetwork(entry.Protocol, options.Transport, options.Network)}}
		port, err := sources.resolvePort(tx, node.Id, entry.Key)
		if err != nil {
			return nil, err
		}
		request.Port = port
		request.Automatic = sources.sourced && sources.source.Kind == "node_generated" && sources.source.Purpose == "listen_port"
		if node.Website && node.Enable {
			request.SharedMode, request.RealityAuth, err = websiteRequestSharing(tx, node.Id, entry, overrides[entry.Key])
			if err != nil {
				return nil, err
			}
		}
		requests = append(requests, request)
	}
	return requests, nil
}

func loadListenerRequests(db *gorm.DB, node model.Node) ([]listenerRequest, error) {
	spec, err := liveVersion(db, node)
	if err != nil {
		return nil, err
	}
	profiles, err := materializedTLSProfiles(db, &spec)
	if err != nil {
		return nil, err
	}
	values, err := materializedOverrides(db, node.Id, spec, profiles)
	if err != nil {
		return nil, err
	}
	overrides, err := validateSpecOverrides(spec, values)
	if err != nil {
		return nil, err
	}
	requests, err := listenerRequests(db, node, spec, overrides)
	if err != nil {
		return nil, err
	}
	return appendWebsiteProbes(db, node, requests)
}

func reserveListenerPort(tx *gorm.DB, nodeID uint, host, key string, endpoint listenerSocket) error {
	query := tx.Where("host = ? AND network = ? AND port = ?", host, endpoint.Network, endpoint.Port)
	var existing model.NodePortReservation
	result := query.First(&existing)
	if result.Error == nil {
		if existing.NodeId == nodeID && existing.ConnectionKey == key {
			return nil
		}
		return errListenerReserved
	}
	if !errors.Is(result.Error, gorm.ErrRecordNotFound) {
		return result.Error
	}
	row := model.NodePortReservation{NodeId: nodeID, ConnectionKey: key, Host: host, Network: endpoint.Network, Port: endpoint.Port}
	result = tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "host"}, {Name: "network"}, {Name: "port"}},
		DoNothing: true,
	}).Create(&row)
	if result.Error != nil || result.RowsAffected != 0 {
		return result.Error
	}
	if err := query.First(&existing).Error; err != nil {
		return err
	}
	if existing.NodeId != nodeID || existing.ConnectionKey != key {
		return errListenerReserved
	}
	return nil
}

func reserveListenerPlan(tx *gorm.DB, nodeID uint, host string, requests []listenerRequest, occupied map[listenerSocket]bool) ([]provisionListener, error) {
	if host == "" && len(requests) > 0 {
		return nil, errors.New("node_physical_host_required")
	}
	plan := listenerReservations{tx: tx, nodeID: nodeID, host: host, occupied: occupied, reserved: make(map[string][]provisionListener, len(requests))}
	for _, request := range requests {
		if request.Port != 0 {
			if err := plan.reserve(request); err != nil {
				return nil, err
			}
		}
	}
	for _, request := range requests {
		if request.Port != 0 {
			continue
		}
		if err := plan.reserveAutomatic(request); err != nil {
			return nil, err
		}
	}
	listeners := make([]provisionListener, 0, len(requests))
	for _, request := range requests {
		listeners = append(listeners, plan.reserved[request.Key]...)
	}
	return listeners, nil
}

func listenerProbes(requests []listenerRequest) []listenerSocket {
	probes := make([]listenerSocket, 0, len(requests))
	seen := map[listenerSocket]bool{}
	add := func(endpoint listenerSocket) {
		for _, socket := range expandSocket(endpoint) {
			if !seen[socket] {
				probes = append(probes, socket)
				seen[socket] = true
			}
		}
	}
	for _, request := range requests {
		if request.Port != 0 {
			add(request.listenerSocket)
			continue
		}
		for _, port := range automaticListenerPorts {
			add(listenerSocket{Network: request.Network, Port: port})
		}
	}
	return probes
}

type listenerInspection struct {
	Arch        string           `json:"arch"`
	ControlPort int              `json:"control_port"`
	Occupied    []listenerSocket `json:"occupied"`
	Error       string           `json:"error"`
}

func inspectListenerSockets(ctx context.Context, client *ssh.Client, install model.NodeInstallation, requests []listenerRequest) (listenerInspection, map[listenerSocket]bool, error) {
	return inspectListeners(requests, func(probes []listenerSocket, fixed []int) ([]byte, error) {
		return hostOperation(ctx, client, "listeners", map[string]interface{}{"probes": probes, "fixed_tcp_ports": fixed})
	})
}
func inspectBootstrapListeners(ctx context.Context, client *ssh.Client, install model.NodeInstallation, requests []listenerRequest) (listenerInspection, map[listenerSocket]bool, error) {
	return inspectListeners(requests, func(probes []listenerSocket, fixed []int) ([]byte, error) {
		return remotePython(ctx, client, install.SSHUser, liveInspectionScript, map[string]interface{}{"id": install.NodeId, "owner": install.OwnerID, "control_port": install.ControlPort, "probes": probes, "fixed_tcp_ports": fixed})
	})
}
func inspectListeners(requests []listenerRequest, call func([]listenerSocket, []int) ([]byte, error)) (listenerInspection, map[listenerSocket]bool, error) {
	var inspection listenerInspection
	var fixedTCP []int
	for _, request := range requests {
		if (request.Network == "tcp" || request.Network == "both") && request.Port != 0 {
			fixedTCP = append(fixedTCP, request.Port)
		}
	}
	output, err := call(listenerProbes(requests), fixedTCP)
	if err != nil {
		return inspection, nil, errPortInspection
	}
	if json.Unmarshal(output, &inspection) != nil {
		return inspection, nil, errPortInspection
	}
	if inspection.Error == errListenerOccupied.Error() {
		return inspection, nil, errListenerOccupied
	}
	if inspection.Error != "" || inspection.ControlPort == 0 {
		return inspection, nil, errPortInspection
	}
	occupied := map[listenerSocket]bool{{Network: "tcp", Port: inspection.ControlPort}: true}
	for _, endpoint := range inspection.Occupied {
		occupied[endpoint] = true
	}
	return inspection, occupied, nil
}

// Applied listeners need no new SSH probe on every reconcile. A new automatic
// request or any changed fixed listener must be checked on its actual host.
func changedListeners(node model.Node, requests []listenerRequest) []listenerRequest {
	var snapshot Snapshot
	_ = json.Unmarshal(node.AppliedSnapshot, &snapshot)
	applied := appliedListenerSockets(snapshot)
	previousShared := snapshotSharedKeys(snapshot)
	currentShared := websiteRequestKeys(requests)
	var changes []listenerRequest
	for _, request := range requests {
		wasDormant := previousShared[request.Key] && (!node.Website || !currentShared[request.Key])
		if wasDormant || !listenerSocketsMatch(applied[request.Key], request) {
			changes = append(changes, request)
		}
	}
	return changes
}

func listenerSocketsMatch(applied map[listenerSocket]bool, request listenerRequest) bool {
	if request.Port == 0 {
		return false
	}
	for _, socket := range expandSocket(request.listenerSocket) {
		if !applied[socket] {
			return false
		}
	}
	return true
}

func appliedListenerSockets(snapshot Snapshot) map[string]map[listenerSocket]bool {
	applied := map[string]map[listenerSocket]bool{}
	add := func(key string, socket listenerSocket) {
		if applied[key] == nil {
			applied[key] = map[listenerSocket]bool{}
		}
		for _, endpoint := range expandSocket(socket) {
			applied[key][endpoint] = true
		}
	}
	for _, listener := range snapshot.ListenerPlan {
		add(listener.Key, listenerSocket{Network: listener.Network, Port: listener.Port})
	}
	for _, inbound := range snapshot.Inbounds {
		if len(snapshot.ListenerPlan) != 0 {
			break
		}
		var options struct {
			Port      int               `json:"listen_port"`
			Transport listenerTransport `json:"transport"`
			Network   string            `json:"network"`
		}
		if json.Unmarshal(inbound.Options, &options) == nil {
			add(inbound.ConnectionKey, listenerSocket{Network: listenerNetwork(inbound.Type, options.Transport, options.Network), Port: options.Port})
		}
	}
	return applied
}

func sameListenerDraft(before, current model.Node) bool {
	return current.Enable == before.Enable && current.TemplateId == before.TemplateId &&
		current.TemplateTargetVersion == before.TemplateTargetVersion &&
		current.SettingsVersion == before.SettingsVersion &&
		current.ManagementGeneration == before.ManagementGeneration &&
		current.Address == before.Address
}

func inspectChangedListeners(ctx context.Context, db *gorm.DB, node model.Node) (map[listenerSocket]bool, error) {
	if !node.Enable || node.TemplateTargetVersion == 0 {
		return nil, nil
	}
	var install model.NodeInstallation
	if err := db.First(&install, whereNodeID, node.Id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	if install.OwnerID == "" || install.PrivateKey == "" {
		return nil, nil
	}
	requests, err := loadListenerRequests(db, node)
	if err != nil {
		return nil, err
	}
	changed := changedListeners(node, requests)
	if len(changed) == 0 {
		return nil, nil
	}
	probeContext, cancel := context.WithTimeout(ctx, portInspectionTimeout)
	defer cancel()
	entry, _, err := managedControlEntry(probeContext, node)
	if err != nil {
		return nil, errPortInspection
	}
	if entry.ssh == nil {
		return nil, errPortInspection
	}
	_, occupied, err := inspectListenerSockets(probeContext, entry.ssh, install, changed)
	return occupied, err
}

func listenerFailureCode(failure error) string {
	if code := nodewebsite.ErrorCode(failure); code != "" {
		return code
	}
	for _, code := range []error{errListenerOccupied, errListenerReserved, errAutoPortsExhausted, errPortInspection, errRealityHandshakeLoop, errNodeDetour, errNodeFirewall, errTrafficAccounting} {
		if errors.Is(failure, code) {
			return code.Error()
		}
	}
	return "structural_update_failed"
}
