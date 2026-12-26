package nodes

import (
	"maps"
	"slices"

	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

type clientConnection struct {
	inbound *model.Inbound
	target  uint
}

// WarpOnlyNodeIDs reports publication restrictions, not access or node credentials.
func WarpOnlyNodeIDs(db *gorm.DB, group string) (map[uint]bool, error) {
	if group != "" && !db.Migrator().HasTable(&model.NodeGroup{}) {
		// Existing formats also support older databases without node groups.
		return map[uint]bool{}, nil
	}
	return StrictWarpOnlyNodeIDs(db, group)
}

// StrictWarpOnlyNodeIDs never treats an unreadable publication policy as an
// ordinary group. Clients without a group cannot inherit any restrictions.
func StrictWarpOnlyNodeIDs(db *gorm.DB, group string) (map[uint]bool, error) {
	ids := map[uint]bool{}
	if group == "" {
		return ids, nil
	}
	var nodes []uint
	if err := db.Model(&model.NodeGroup{}).Where("`group` = ? AND warp_only = ?", group, true).Pluck("node_id", &nodes).Error; err != nil {
		return nil, err
	}
	for _, id := range nodes {
		ids[id] = true
	}
	return ids, nil
}

// ConfirmedSubscription contains the applied node endpoints eligible to serve
// as chain targets. A renderer must omit direct entries for WarpOnly nodes.
type ConfirmedSubscription struct {
	Inbounds []*model.Inbound
	WarpOnly map[uint]bool
}

// NewConfirmedSubscription preserves the source IDs and publication mode
// before rendering chains. A grouped client requires a readable group policy.
func NewConfirmedSubscription(db *gorm.DB, client model.Client) (*ConfirmedSubscription, error) {
	return confirmedSubscription(db, client, StrictWarpOnlyNodeIDs)
}

type publicationModeReader func(*gorm.DB, string) (map[uint]bool, error)

func confirmedSubscription(db *gorm.DB, client model.Client, readModes publicationModeReader) (*ConfirmedSubscription, error) {
	warpOnly, err := readModes(db, client.Group)
	if err != nil {
		return nil, err
	}
	connections, err := clientConnections(db, client)
	if err != nil {
		return nil, err
	}
	inbounds := make([]*model.Inbound, 0, len(connections))
	for _, connection := range connections {
		if connection.inbound.Type != "shadowtls" {
			inbounds = append(inbounds, connection.inbound)
		}
	}
	return &ConfirmedSubscription{Inbounds: inbounds, WarpOnly: warpOnly}, nil
}

// ClashSubscription preserves the existing Clash API.
type ClashSubscription = ConfirmedSubscription

func NewClashSubscription(db *gorm.DB, client model.Client) (*ClashSubscription, error) {
	return confirmedSubscription(db, client, WarpOnlyNodeIDs)
}

// ClientInbounds supplies directly publishable endpoints for link subscriptions.
func ClientInbounds(db *gorm.DB, client model.Client) ([]*model.Inbound, error) {
	inbounds, _, err := ClientInboundsWithPolicy(db, client)
	return inbounds, err
}

// ClientInboundsWithPolicy returns the exact policy used to filter the list,
// so a renderer that rechecks the snapshot can reject an in-flight policy edit.
func ClientInboundsWithPolicy(db *gorm.DB, client model.Client) ([]*model.Inbound, map[uint]bool, error) {
	sub, err := confirmedSubscription(db, client, WarpOnlyNodeIDs)
	if err != nil {
		return nil, nil, err
	}
	return slices.DeleteFunc(sub.Inbounds, func(in *model.Inbound) bool {
		return sub.WarpOnly[in.SourceNodeID]
	}), sub.WarpOnly, nil
}

type nativeTarget struct {
	id       uint
	outbound map[string]any
}

// NativeSubscription keeps transport references separate from the local inbound model.
type NativeSubscription struct {
	WarpOnly   map[uint]bool
	Inbounds   []*model.Inbound
	remote     map[*model.Inbound]uint
	targets    []nativeTarget
	transports map[uint][]map[string]any
	tags       map[string]bool
}

func NewNativeSubscription(db *gorm.DB, client model.Client) (*NativeSubscription, error) {
	warpOnly, err := WarpOnlyNodeIDs(db, client.Group)
	if err != nil {
		return nil, err
	}
	connections, err := clientConnections(db, client)
	if err != nil {
		return nil, err
	}
	s := &NativeSubscription{
		WarpOnly:   warpOnly,
		Inbounds:   make([]*model.Inbound, 0, len(connections)),
		remote:     make(map[*model.Inbound]uint, len(connections)),
		transports: make(map[uint][]map[string]any),
	}
	for _, connection := range connections {
		if warpOnly[connection.inbound.SourceNodeID] {
			continue
		}
		s.Inbounds = append(s.Inbounds, connection.inbound)
		s.remote[connection.inbound] = connection.target
	}
	return s, nil
}

// Capture records rendered endpoints and keeps ShadowTLS out of the selector.
func (s *NativeSubscription) Capture(inbound *model.Inbound, outbound map[string]any, tags map[string]bool) bool {
	target, remote := s.remote[inbound]
	if !remote {
		return true
	}
	s.tags = tags
	switch inbound.Type {
	case "shadowtls":
		if target != 0 {
			s.transports[target] = append(s.transports[target], outbound)
		}
		return false
	case "vless":
		s.targets = append(s.targets, nativeTarget{inbound.Id, outbound})
	}
	return true
}

// AddTransports publishes each ShadowTLS layer once, with a selectable VLESS
// endpoint for every supported address pair.
func (s *NativeSubscription) AddTransports(outbounds *[]map[string]any, tags *[]string, uniqueTag func(string, map[string]bool) string) {
	added := map[string]bool{}
	for _, target := range s.targets {
		targetTag, _ := target.outbound["tag"].(string)
		for _, layer := range s.transports[target.id] {
			layerTag, _ := layer["tag"].(string)
			if !added[layerTag] {
				*outbounds = append(*outbounds, layer)
				added[layerTag] = true
			}
			tag := uniqueTag(targetTag+" · "+layerTag, s.tags)
			s.tags[tag] = true
			chained := maps.Clone(target.outbound)
			chained["detour"], chained["tag"] = layerTag, tag
			*outbounds = append(*outbounds, chained)
			*tags = append(*tags, tag)
		}
	}
}
