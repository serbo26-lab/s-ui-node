package nodes

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

type NodeGroupsRequest struct {
	NodeID           uint     `json:"node_id"`
	ExpectedRevision uint64   `json:"expected_revision"`
	Groups           []string `json:"groups"`
}

func SaveNodeGroups(request NodeGroupsRequest, actor string) error {
	if request.NodeID == 0 || request.Groups == nil {
		return errors.New("node_groups_invalid")
	}
	groups := slices.Clone(request.Groups)
	slices.Sort(groups)
	for index, group := range groups {
		if strings.TrimSpace(group) == "" || index > 0 && group == groups[index-1] {
			return errors.New("node_groups_invalid")
		}
	}
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		return saveNodeGroups(tx, request, groups, actor)
	})
}

func saveNodeGroups(tx *gorm.DB, request NodeGroupsRequest, groups []string, actor string) error {
	var node model.Node
	if err := tx.First(&node, request.NodeID).Error; err != nil {
		return err
	}
	if !managedNodeModel(node) {
		return errors.New("unknown_node")
	}
	if node.GroupRevision != request.ExpectedRevision {
		return errors.New("node_groups_conflict")
	}
	previous := []string{}
	if err := tx.Model(&model.NodeGroup{}).Where(whereNodeID, node.Id).Order("`group`").Pluck("group", &previous).Error; err != nil {
		return err
	}
	if slices.Equal(previous, groups) {
		return nil
	}
	var clients []model.Client
	bindings := tx.Model(&model.ClientNode{}).Select("client_id").Where(whereNodeID, node.Id)
	if err := tx.Where("id IN (?) OR `group` IN ?", bindings, append(slices.Clone(previous), groups...)).Order("id").Find(&clients).Error; err != nil {
		return err
	}
	result := tx.Model(&node).Where("group_revision = ?", request.ExpectedRevision).Update("group_revision", request.ExpectedRevision+1)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errors.New("node_groups_conflict")
	}
	if err := replaceNodeGroups(tx, node.Id, groups); err != nil {
		return err
	}
	targets, err := applyClientGroupAssignments(tx, clients)
	if err != nil {
		return err
	}
	if err := database.QueueNodeTasks(tx, targets, "access"); err != nil {
		return err
	}
	body, _ := json.Marshal(request)
	return tx.Create(&model.Changes{DateTime: time.Now().Unix(), Actor: actor, Key: "node-groups", Action: "edit", Obj: body}).Error
}

func replaceNodeGroups(tx *gorm.DB, id uint, groups []string) error {
	if err := tx.Where(whereNodeID, id).Delete(&model.NodeGroup{}).Error; err != nil {
		return err
	}
	rows := make([]model.NodeGroup, 0, len(groups))
	for _, group := range groups {
		rows = append(rows, model.NodeGroup{NodeId: id, Group: group})
	}
	if len(rows) == 0 {
		return nil
	}
	return tx.Create(&rows).Error
}

func applyClientGroupAssignments(tx *gorm.DB, clients []model.Client) ([]uint, error) {
	changed := []uint{}
	for index := range clients {
		client := &clients[index]
		config := slices.Clone(client.Config)
		if err := PrepareClientCredentials(tx, client); err != nil {
			return nil, err
		}
		if !bytes.Equal(config, client.Config) || client.NodeAccessChanged {
			if err := tx.Model(client).Updates(map[string]any{
				"config": client.Config, "node_generation": client.NodeGeneration,
				"node_assignment_revision": client.NodeAssignmentRevision,
			}).Error; err != nil {
				return nil, err
			}
		}
		if err := saveWholeNodeAssignments(tx, client); err != nil {
			return nil, err
		}
		if client.NodeAccessChanged {
			changed = append(changed, client.Id)
		}
	}
	return database.ClientNodeTargets(tx, changed)
}

func hydrateNodeUsage(tx *gorm.DB, nodes []model.Node) error {
	var groups []model.NodeGroup
	if tx.Migrator().HasTable(&model.NodeGroup{}) {
		if err := tx.Order("node_id, `group`").Find(&groups).Error; err != nil {
			return err
		}
	}
	byNode := map[uint][]string{}
	for _, group := range groups {
		byNode[group.NodeId] = append(byNode[group.NodeId], group.Group)
	}
	var counts []struct {
		NodeId uint
		Count  int64
	}
	err := tx.Model(&model.ClientNode{}).Select("client_nodes.node_id, COUNT(*) AS count").
		Joins("JOIN clients ON clients.id = client_nodes.client_id").Where("client_nodes.active = ?", true).
		Group("client_nodes.node_id").Scan(&counts).Error
	if err != nil {
		return err
	}
	clients := map[uint]int64{}
	for _, count := range counts {
		clients[count.NodeId] = count.Count
	}
	for index := range nodes {
		nodes[index].Groups = append([]string{}, byNode[nodes[index].Id]...)
		nodes[index].Usage = model.NodeUsage{Clients: clients[nodes[index].Id], Groups: int64(len(nodes[index].Groups))}
	}
	return nil
}
