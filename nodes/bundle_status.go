package nodes

import (
	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

func hydrateNodeStatus(db *gorm.DB, nodes []model.Node, members []model.NodeTemplateMember) error {
	selections := map[uint][]uint{}
	for _, member := range members {
		selections[member.TemplateId] = append(selections[member.TemplateId], member.InboundId)
	}
	for i := range nodes {
		nodes[i].InboundTemplateIds = selections[nodes[i].TemplateId]
		nodes[i].AgentTrafficAvailable = nodes[i].TrafficProcess != ""
		nodes[i].DisableConfirmed = disableConfirmed(nodes[i])
		if !managedNodeModel(nodes[i]) {
			nodes[i].LastError = "unsupported_node_model"
			continue
		}
		fresh, err := Compile(db, nodes[i])
		if err != nil {
			nodes[i].Pending = true
			nodes[i].LastError = "compile_failed"
			continue
		}
		fingerprint, err := snapshotFingerprint(fresh)
		if err != nil {
			return err
		}
		nodes[i].Pending = nodes[i].LastSeen == 0 || nodes[i].DesiredRevision == 0 || nodes[i].DesiredRevision != nodes[i].AppliedRevision || fingerprint != nodes[i].DesiredFingerprint
		if nodes[i].TemplateTargetVersion > 0 && (nodes[i].TemplateTargetVersion != nodes[i].MaterializedTemplateVersion || nodes[i].TemplateTargetVersion != nodes[i].AppliedTemplateVersion) {
			nodes[i].Pending = true
		}
	}
	return nil
}
