package nodes

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"sort"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

func nodeIDList(raw json.RawMessage) ([]uint, error) {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, errors.New("nodes must be an array, not null")
	}
	var ids []uint
	if len(raw) == 0 || json.Unmarshal(raw, &ids) != nil {
		return nil, errors.New("nodes must contain numeric IDs")
	}
	seen := map[uint]bool{}
	for _, id := range ids {
		if id == 0 || seen[id] {
			return nil, errors.New("nodes contains zero or duplicate IDs")
		}
		seen[id] = true
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids, nil
}

// Node inbound IDs are a read-only projection of applied listeners.
func wholeNodeSelection(tx *gorm.DB, client *model.Client) ([]uint, error) {
	projection, previous, err := database.NodeProjection(tx, client.Id)
	if err != nil {
		return nil, err
	}
	direct, inherited, err := selectedNodeSources(tx, client)
	if err != nil {
		return nil, err
	}
	selected := uniqueNodeIDs(append(slices.Clone(direct), inherited...))
	if err := validateWholeNodeSelection(tx, selected); err != nil {
		return nil, err
	}
	if client.NodeInbounds != nil {
		echo, err := nodeIDList(client.NodeInbounds)
		if err != nil {
			return nil, errors.New("nodeinbounds_read_only_use_nodes")
		}
		if !reflect.DeepEqual(echo, projection) || !reflect.DeepEqual(selected, previous) {
			return nil, errors.New("nodeinbounds_read_only_use_nodes")
		}
	}
	// Persist the resolved manual selection after the client receives its ID.
	client.DirectNodes, _ = json.Marshal(direct)
	client.Nodes = nil
	return selected, nil
}

func saveWholeNodeAssignments(tx *gorm.DB, client *model.Client) error {
	direct, inherited, err := selectedNodeSources(tx, client)
	if err != nil {
		return err
	}
	ids := uniqueNodeIDs(append(slices.Clone(direct), inherited...))
	var rows []model.ClientNode
	if err := tx.Where("client_id = ?", client.Id).Find(&rows).Error; err != nil {
		return err
	}
	wanted := map[uint]bool{}
	existing := map[uint]bool{}
	for _, id := range ids {
		wanted[id] = true
	}
	for _, row := range rows {
		existing[row.NodeId] = true
		if err := saveClientNodeBinding(tx, row, wanted[row.NodeId], slices.Contains(direct, row.NodeId)); err != nil {
			return err
		}
	}
	for _, id := range ids {
		if !existing[id] {
			if err := tx.Model(&model.ClientNode{}).Create(map[string]any{"client_id": client.Id, "node_id": id,
				"active": true, "manual": slices.Contains(direct, id), "generation": 1}).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

func saveClientNodeBinding(tx *gorm.DB, row model.ClientNode, active, manual bool) error {
	if !row.Active && !active || row.Active == active && row.IsManual() == manual {
		return nil
	}
	if row.Active != active {
		row.Generation++
	}
	return tx.Model(&row).Updates(map[string]any{"active": active, "manual": manual, "generation": row.Generation}).Error
}

func selectedNodeSources(tx *gorm.DB, client *model.Client) ([]uint, []uint, error) {
	var previous []model.ClientNode
	if err := tx.Where("client_id = ? AND active = ?", client.Id, true).Find(&previous).Error; err != nil {
		return nil, nil, err
	}
	inherited, err := groupNodeIDs(tx, client.Group)
	if err != nil {
		return nil, nil, err
	}
	manual := []uint{}
	previousNodes := []uint{}
	priorInherited := slices.Clone(inherited)
	for _, row := range previous {
		previousNodes = append(previousNodes, row.NodeId)
		if row.IsManual() {
			manual = append(manual, row.NodeId)
		} else {
			priorInherited = append(priorInherited, row.NodeId)
		}
	}
	manual, err = incomingDirectNodes(client, uniqueNodeIDs(manual), uniqueNodeIDs(previousNodes), priorInherited)
	return uniqueNodeIDs(manual), inherited, err
}

func incomingDirectNodes(client *model.Client, previous, effective, inherited []uint) ([]uint, error) {
	direct := previous
	var err error
	if client.DirectNodes != nil {
		direct, err = nodeIDList(client.DirectNodes)
		if err != nil {
			return nil, err
		}
	}
	if client.Nodes == nil {
		return direct, nil
	}
	requested, err := nodeIDList(client.Nodes)
	if err != nil {
		return nil, err
	}
	if client.Id == 0 && client.DirectNodes == nil {
		return requested, nil
	}
	// An unchanged source projection must not hide an edit through the original
	// nodes field. Explicit source edits take priority over an echoed total.
	if client.DirectNodes != nil && (client.Id == 0 || !slices.Equal(direct, previous) || slices.Equal(requested, effective)) {
		return direct, nil
	}
	selected := []uint{}
	for _, id := range requested {
		if slices.Contains(previous, id) || !slices.Contains(inherited, id) {
			selected = append(selected, id)
		}
	}
	return selected, nil
}

func groupNodeIDs(tx *gorm.DB, group string) ([]uint, error) {
	ids := []uint{}
	if group == "" || !tx.Migrator().HasTable(&model.NodeGroup{}) {
		return ids, nil
	}
	err := tx.Model(&model.NodeGroup{}).Where("`group` = ?", group).Order("node_id").Pluck("node_id", &ids).Error
	return ids, err
}

func uniqueNodeIDs(ids []uint) []uint {
	slices.Sort(ids)
	return slices.Compact(ids)
}

// DeleteClientAssignments queues access removal and retains revocation fences.
// The caller deletes the client in the same transaction.
func DeleteClientAssignments(tx *gorm.DB, ids []uint) error {
	if err := database.FlushNodeCharts(tx); err != nil {
		return err
	}
	if err := tx.Where("client_id IN ?", ids).Delete(&model.NodeClientTraffic{}).Error; err != nil {
		return err
	}
	return database.RevokeClientNodes(tx, ids)
}

func validateWholeNodeSelection(tx *gorm.DB, selected []uint) error {
	if len(selected) > 0 {
		var count int64
		if err := tx.Model(&model.Node{}).Where("id IN ? AND assignment_mode = ? AND agent_protocol = ? AND template_target_version > 0", selected, model.NodeAssignmentWhole, 2).Count(&count).Error; err != nil {
			return err
		}
		if count != int64(len(selected)) {
			return errors.New("unknown_node")
		}
	}
	return nil
}
