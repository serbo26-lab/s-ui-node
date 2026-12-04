package nodes

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodewebsite"
	"gorm.io/gorm"
)

const websiteTCPKey = "website/shared/tcp"
const websiteUDPKey = "website/shared/udp"

func websitePortKey(network string) string {
	if network == "udp" {
		return websiteUDPKey
	}
	return websiteTCPKey
}

func websiteReservationKey(key string) bool { return key == websiteTCPKey || key == websiteUDPKey }

// Only fully known listener policy fields classify sharing. Authentication
// identities are resolved separately without allocating generated material.
func websiteRequestSharing(tx *gorm.DB, nodeID uint, entry SpecEntry, overrides []SpecOverride) (string, []string, error) {
	options, sources, err := websiteRequestOptions(entry, overrides)
	if err != nil || options == nil {
		return "", nil, err
	}
	mode := nodewebsite.SharedMode(options)
	if mode != "reality" {
		return mode, nil, nil
	}
	identities, err := websiteRealityAuth(tx, nodeID, entry.Key, sources, options)
	return mode, identities, err
}

func websiteRequestOptions(entry SpecEntry, overrides []SpecOverride) (map[string]any, map[string]ValueSource, error) {
	var options map[string]any
	if err := json.Unmarshal(entry.Options, &options); err != nil || options == nil {
		return nil, nil, errors.New("invalid node inbound options")
	}
	sources, removed := resolvedEntrySources(entry.Sources, overrides)
	paths := make([]string, 0, len(sources))
	for path := range sources {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		source := sources[path]
		if source.Kind != "literal" {
			if websitePolicyPath(path) {
				return nil, nil, nil
			}
			continue
		}
		var value any
		if err := json.Unmarshal(source.Value, &value); err != nil {
			return nil, nil, err
		}
		if err := setOption(options, path, value, false); err != nil {
			return nil, nil, err
		}
	}
	for _, path := range removed {
		if err := setOption(options, path, nil, true); err != nil {
			return nil, nil, err
		}
	}
	options["type"] = entry.Protocol
	return options, sources, nil
}

func websitePolicyPath(path string) bool {
	for _, field := range []string{"/listen", "/transport", "/version", "/obfs", "/detour", "/tls/enabled", "/tls/min_version", "/tls/max_version", "/tls/ech", "/tls/client_authentication", "/tls/client_certificate", "/tls/client_certificate_path", "/tls/client_certificate_public_key_sha256", "/tls/cipher_suites", "/tls/curve_preferences", "/tls/reality/enabled"} {
		if path == field || strings.HasPrefix(path, field+"/") || strings.HasPrefix(field, path+"/") {
			return true
		}
	}
	return false
}

// A generated private key that does not exist yet is a new, node-local
// identity. This read-only preflight never allocates keys or short IDs.
func websiteRealityAuth(tx *gorm.DB, nodeID uint, key string, sources map[string]ValueSource, options map[string]any) ([]string, error) {
	fresh, unknown, err := resolveWebsiteAuthField(tx, nodeID, key, "/tls/reality/private_key", "reality_private_key", sources, options)
	if err != nil || unknown {
		return nil, err
	}
	if fresh {
		return []string{fmt.Sprintf("generated/%d/%s", nodeID, key)}, nil
	}
	missing, unknown, err := resolveWebsiteAuthField(tx, nodeID, key, "/tls/reality/short_id", "reality_short_id", sources, options)
	if err != nil || missing || unknown {
		return nil, err
	}
	identities, err := nodewebsite.RealityAuthKeys(options)
	if err != nil {
		// An incomplete identity may own the first stage, but cannot justify
		// merging a second authentication stage until it is resolved.
		return nil, nil
	}
	return identities, nil
}

func resolveWebsiteAuthField(tx *gorm.DB, nodeID uint, key, path, purpose string, sources map[string]ValueSource, options map[string]any) (missing, unknown bool, err error) {
	source, exists := sources[path]
	if !exists || source.Kind == "literal" {
		return false, false, nil
	}
	if source.Kind != "node_generated" || source.Purpose != purpose {
		return false, true, nil
	}
	value, err := loadGeneratedValue(tx, nodeID, key, purpose)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return true, false, nil
	}
	if err != nil {
		return false, false, err
	}
	var decoded any
	if err := json.Unmarshal(value, &decoded); err != nil {
		return false, false, err
	}
	return false, false, setOption(options, path, decoded, false)
}

func websiteRequestKeys(requests []listenerRequest) map[string]bool {
	keys := map[string]bool{}
	anchors := map[string]bool{}
	reality := websiteRealitySelection{identities: map[string]bool{}}
	for _, request := range requests {
		if !websiteSharedCandidate(request) {
			continue
		}
		if request.SharedMode == "reality" {
			if !reality.add(request.RealityAuth) {
				continue
			}
		} else if !selectWebsiteAnchor(request.SharedMode, anchors) {
			continue
		}
		keys[request.Key] = true
	}
	return keys
}

func websiteSharedCandidate(request listenerRequest) bool {
	return request.SharedMode != "" && (request.Automatic || request.Port == 443)
}

func selectWebsiteAnchor(mode string, anchors map[string]bool) bool {
	switch mode {
	case "shadowtls", "trojan", "hysteria2":
		if anchors[mode] {
			return false
		}
		anchors[mode] = true
	}
	return true
}

type websiteRealitySelection struct {
	identities map[string]bool
	selected   bool
	unknown    bool
}

func (selection *websiteRealitySelection) add(identities []string) bool {
	if selection.unknown || len(identities) == 0 && selection.selected {
		return false
	}
	for _, identity := range identities {
		if identity == "" || selection.identities[identity] {
			return false
		}
	}
	for _, identity := range identities {
		selection.identities[identity] = true
	}
	selection.selected, selection.unknown = true, len(identities) == 0
	return true
}

func websiteUDPSelected(requests []listenerRequest, keys map[string]bool) bool {
	for _, request := range requests {
		if keys[request.Key] && request.SharedMode == "hysteria2" {
			return true
		}
	}
	return false
}

func ordinaryListenerRequests(requests []listenerRequest) []listenerRequest {
	result := make([]listenerRequest, 0, len(requests))
	for _, request := range requests {
		if !websiteReservationKey(request.Key) {
			result = append(result, request)
		}
	}
	return result
}

func appendWebsiteProbes(db *gorm.DB, node model.Node, requests []listenerRequest) ([]listenerRequest, error) {
	if !node.Website || !node.Enable {
		return requests, nil
	}
	keys := websiteRequestKeys(requests)
	networks := []string{"tcp"}
	if websiteUDPSelected(requests, keys) {
		networks = append(networks, "udp")
	}
	host := physicalNodeHost(db, node)
	for _, network := range networks {
		var row model.NodePortReservation
		result := db.Where("node_id = ? AND host = ? AND connection_key = ?", node.Id, host, websitePortKey(network)).Find(&row)
		if result.Error != nil {
			return nil, result.Error
		}
		requests = append(requests, listenerRequest{Key: websitePortKey(network), listenerSocket: listenerSocket{Network: network, Port: row.Port}})
	}
	return requests, nil
}

func websiteOwnedReservations(db *gorm.DB, nodeID uint, host string) ([]model.NodePortReservation, error) {
	var rows []model.NodePortReservation
	err := db.Where("node_id = ? AND host = ? AND connection_key IN ?", nodeID, host, []string{websiteTCPKey, websiteUDPKey}).Find(&rows).Error
	if err != nil {
		return nil, err
	}
	ports := map[string]int{}
	for _, row := range rows {
		if row.Port < 1 || row.Port > 65535 || row.Network != "tcp" && row.Network != "udp" || row.ConnectionKey != websitePortKey(row.Network) || ports[row.Network] != 0 {
			return nil, errors.New("node_website_shared_invalid")
		}
		ports[row.Network] = row.Port
	}
	return rows, nil
}

func reserveNodeListenerPlan(tx *gorm.DB, node model.Node, host string, requests []listenerRequest, occupied map[listenerSocket]bool) ([]provisionListener, error) {
	requests = ordinaryListenerRequests(requests)
	rows, err := websiteOwnedReservations(tx, node.Id, host)
	if err != nil {
		return nil, err
	}
	keys := websiteRequestKeys(requests)
	udp := websiteUDPSelected(requests, keys)
	if err := releaseUnusedWebsiteReservations(tx, node, rows, requests, keys, udp); err != nil {
		return nil, err
	}
	rows, err = websiteOwnedReservations(tx, node.Id, host)
	if err != nil {
		return nil, err
	}
	aliases := websiteAliases(rows, requests, keys)
	dormant := websiteDormantListeners(node, requests, keys)
	plan := listenerReservations{tx: tx, nodeID: node.Id, host: host, occupied: occupied, reserved: map[string][]provisionListener{}, aliases: aliases, dormant: dormant}
	listeners, err := reserveCanonicalWebsiteListeners(plan, requests)
	if err != nil || !node.Website || !node.Enable {
		return listeners, err
	}
	if err := reserveWebsiteNetwork(plan, "tcp", listeners, keys, requests); err != nil {
		return nil, err
	}
	if udp {
		if err := reserveWebsiteNetwork(plan, "udp", listeners, keys, requests); err != nil {
			return nil, err
		}
	}
	return listeners, nil
}

func websiteDormantListeners(node model.Node, requests []listenerRequest, keys map[string]bool) map[listenerSocket]map[string]bool {
	result := map[listenerSocket]map[string]bool{}
	if !node.Enable || !node.Website {
		return result
	}
	for _, request := range requests {
		if !keys[request.Key] || request.Port == 0 {
			continue
		}
		for _, socket := range expandSocket(request.listenerSocket) {
			if result[socket] == nil {
				result[socket] = map[string]bool{}
			}
			result[socket][request.Key] = true
		}
	}
	return result
}

func releaseUnusedWebsiteReservations(tx *gorm.DB, node model.Node, rows []model.NodePortReservation, requests []listenerRequest, keys map[string]bool, udp bool) error {
	for _, row := range rows {
		keep := node.Enable && node.Website && (row.Network == "tcp" || udp)
		for _, request := range requests {
			if request.Port == row.Port && (request.Network == row.Network || request.Network == "both") && !keys[request.Key] {
				keep = false
			}
		}
		if !keep {
			if err := tx.Delete(&row).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

func websiteAliases(rows []model.NodePortReservation, requests []listenerRequest, keys map[string]bool) map[listenerSocket]map[string]bool {
	aliases := map[listenerSocket]map[string]bool{}
	for _, row := range rows {
		socket := listenerSocket{Network: row.Network, Port: row.Port}
		aliases[socket] = map[string]bool{}
		for _, request := range requests {
			if keys[request.Key] && (request.Port == row.Port || request.Automatic && request.Port == 0) && request.Network == row.Network {
				aliases[socket][request.Key] = true
			}
		}
	}
	return aliases
}

func reserveCanonicalWebsiteListeners(plan listenerReservations, requests []listenerRequest) ([]provisionListener, error) {
	if plan.host == "" && len(requests) > 0 {
		return nil, errors.New("node_physical_host_required")
	}
	if err := validateCanonicalListenerClaims(requests); err != nil {
		return nil, err
	}
	for _, request := range requests {
		if request.Port != 0 {
			if err := plan.reserve(request); err != nil {
				return nil, err
			}
		}
	}
	for _, request := range requests {
		if request.Port == 0 {
			if err := plan.reserveAutomatic(request); err != nil {
				return nil, err
			}
		}
	}
	var listeners []provisionListener
	for _, request := range requests {
		listeners = append(listeners, plan.reserved[request.Key]...)
	}
	return listeners, nil
}

func validateCanonicalListenerClaims(requests []listenerRequest) error {
	owners := map[listenerSocket]string{}
	for _, request := range requests {
		if request.Port == 0 {
			continue
		}
		for _, socket := range expandSocket(request.listenerSocket) {
			if key, exists := owners[socket]; exists && key != request.Key {
				return errListenerReserved
			}
			owners[socket] = request.Key
		}
	}
	return nil
}

func websiteManualPort(requests []listenerRequest, keys map[string]bool, network string) bool {
	for _, request := range requests {
		if keys[request.Key] && !request.Automatic && request.Port == 443 && request.Network == network {
			return true
		}
	}
	return false
}

func reserveWebsiteNetwork(plan listenerReservations, network string, listeners []provisionListener, keys map[string]bool, requests []listenerRequest) error {
	if plan.host == "" {
		return errors.New("node_physical_host_required")
	}
	var current model.NodePortReservation
	if err := plan.tx.Where("node_id = ? AND host = ? AND connection_key = ?", plan.nodeID, plan.host, websitePortKey(network)).Find(&current).Error; err != nil {
		return err
	}
	ports := automaticListenerPorts
	manual := websiteManualPort(requests, keys, network)
	if manual {
		if current.Port != 0 && current.Port != 443 {
			return errListenerReserved
		}
		ports = []int{443}
	}
	if current.Port != 0 {
		ports = []int{current.Port}
	}
	for _, port := range ports {
		err := reserveWebsiteSocket(plan.tx, plan.nodeID, plan.host, listenerSocket{Network: network, Port: port}, listeners, keys, plan.occupied)
		if err == nil {
			return nil
		}
		if !errors.Is(err, errListenerReserved) && !errors.Is(err, errListenerOccupied) {
			return err
		}
		if current.Port != 0 || manual {
			return err
		}
	}
	return errAutoPortsExhausted
}

func reserveWebsiteSocket(tx *gorm.DB, nodeID uint, host string, socket listenerSocket, listeners []provisionListener, keys map[string]bool, occupied map[listenerSocket]bool) error {
	if occupied[socket] {
		return errListenerOccupied
	}
	var row model.NodePortReservation
	result := tx.Where("host = ? AND network = ? AND port = ?", host, socket.Network, socket.Port).Find(&row)
	if result.Error != nil {
		return result.Error
	}
	key := websitePortKey(socket.Network)
	if result.RowsAffected == 0 {
		return reserveListenerPort(tx, nodeID, host, key, socket)
	}
	if row.NodeId != nodeID {
		return errListenerReserved
	}
	if row.ConnectionKey == key {
		return nil
	}
	if !websiteCanonicalOwner(row, listeners, keys) {
		return errListenerReserved
	}
	result = tx.Model(&model.NodePortReservation{}).Where("id = ? AND node_id = ? AND connection_key = ?", row.Id, nodeID, row.ConnectionKey).Update("connection_key", key)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errListenerReserved
	}
	return nil
}

func websiteCanonicalOwner(row model.NodePortReservation, listeners []provisionListener, keys map[string]bool) bool {
	if !keys[row.ConnectionKey] {
		return false
	}
	for _, listener := range listeners {
		if listener.Key == row.ConnectionKey && listener.Network == row.Network && listener.Port == row.Port {
			return true
		}
	}
	return false
}

// Called only after materialization, within the compiler's transaction.
func websiteSharing(tx *gorm.DB, node model.Node) (uint16, uint16, map[string]bool, error) {
	if !node.Website || !node.Enable {
		return 0, 0, nil, nil
	}
	host := physicalNodeHost(tx, node)
	rows, err := websiteOwnedReservations(tx, node.Id, host)
	if err != nil {
		return 0, 0, nil, err
	}
	ports := map[string]uint16{}
	for _, row := range rows {
		ports[row.Network] = uint16(row.Port)
	}
	if ports["tcp"] == 0 {
		return 0, 0, nil, errors.New("node_website_shared_invalid")
	}
	requests, err := loadListenerRequests(tx, node)
	if err != nil {
		return 0, 0, nil, err
	}
	keys := websiteRequestKeys(requests)
	var inbounds []model.NodeInbound
	if err := tx.Where("node_id = ? AND enable = true AND retired = false", node.Id).Find(&inbounds).Error; err != nil {
		return 0, 0, nil, err
	}
	if err := filterWebsiteSharing(requests, keys, inbounds); err != nil {
		return 0, 0, nil, err
	}
	if websiteUDPSelected(requests, keys) && ports["udp"] == 0 {
		return 0, 0, nil, errors.New("node_website_shared_invalid")
	}
	return ports["tcp"], ports["udp"], keys, nil
}

// A second, materialized check cannot add stages that preflight excluded.
// This also catches restored or replaced generated material before publication.
func filterWebsiteSharing(requests []listenerRequest, keys map[string]bool, inbounds []model.NodeInbound) error {
	resolved := map[string]map[string]any{}
	for _, in := range inbounds {
		if !keys[in.ConnectionKey] {
			continue
		}
		var options map[string]any
		if err := json.Unmarshal(in.Options, &options); err != nil || options == nil {
			return errors.New("invalid node inbound options")
		}
		options["type"] = in.Type
		resolved[in.ConnectionKey] = options
	}
	reality := websiteRealitySelection{identities: map[string]bool{}}
	for _, request := range requests {
		if !keys[request.Key] {
			continue
		}
		options := resolved[request.Key]
		if nodewebsite.SharedMode(options) != request.SharedMode || !selectMaterializedReality(request.SharedMode, options, &reality) {
			delete(keys, request.Key)
		}
	}
	return nil
}

func selectMaterializedReality(mode string, options map[string]any, selection *websiteRealitySelection) bool {
	if mode != "reality" {
		return true
	}
	identities, err := nodewebsite.RealityAuthKeys(options)
	return err == nil && selection.add(identities)
}

func captureListenerPlan(tx *gorm.DB, node model.Node, inbounds []model.NodeInbound) ([]provisionListener, error) {
	var listeners []provisionListener
	for _, in := range inbounds {
		var options listenerOptions
		if err := json.Unmarshal(in.Options, &options); err != nil {
			return nil, err
		}
		var port int
		if err := json.Unmarshal(options.Port, &port); err != nil {
			return nil, err
		}
		for _, socket := range expandSocket(listenerSocket{Network: listenerNetwork(in.Type, options.Transport, options.Network), Port: port}) {
			listeners = append(listeners, provisionListener{Key: in.ConnectionKey, Network: socket.Network, Port: socket.Port})
		}
	}
	if node.Website && node.Enable {
		rows, err := websiteOwnedReservations(tx, node.Id, physicalNodeHost(tx, node))
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			listeners = append(listeners, provisionListener{Key: row.ConnectionKey, Network: row.Network, Port: row.Port})
		}
	}
	return listeners, nil
}

func snapshotSharedKeys(snapshot Snapshot) map[string]bool {
	keys := map[string]bool{}
	settings, err := nodewebsite.SettingsFromConfig(snapshot.Deployment.Config)
	if err != nil || settings == nil {
		return keys
	}
	tags := map[string]bool{}
	for _, tag := range settings.Shared {
		tags[tag] = true
	}
	for _, in := range snapshot.Inbounds {
		if tags[serverTag(snapshot.Node.Id, in.Id)] {
			keys[in.ConnectionKey] = true
		}
	}
	return keys
}
