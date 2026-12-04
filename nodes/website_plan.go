package nodes

import (
	"encoding/json"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodewebsite"
)

type WebsiteConnectionPlan struct {
	ID           uint   `json:"id"`
	Tag          string `json:"tag"`
	Protocol     string `json:"protocol"`
	OriginalPort int    `json:"original_port"`
	Port         int    `json:"port"`
	Masked       bool   `json:"masked"`
	Shared       bool   `json:"shared"`
	Reason       string `json:"reason"`
}

type WebsitePlan struct {
	NodeID      uint                    `json:"node_id"`
	Enabled     bool                    `json:"enabled"`
	Applied     bool                    `json:"applied"`
	Pending     bool                    `json:"pending"`
	PublicPort  uint16                  `json:"public_port"`
	UDPPort     uint16                  `json:"udp_port"`
	Connections []WebsiteConnectionPlan `json:"connections"`
}

// ReadWebsitePlan reports confirmed public endpoints. It never allocates a
// socket, resolves a source, installs nginx or exposes the saved delivery JSON.
func ReadWebsitePlan(id uint) (WebsitePlan, error) {
	db := database.GetDB()
	var node model.Node
	if err := db.First(&node, id).Error; err != nil {
		return WebsitePlan{}, err
	}
	var inbounds []model.NodeInbound
	if err := db.Where("node_id = ? AND retired = false", id).Order("id").Find(&inbounds).Error; err != nil {
		return WebsitePlan{}, err
	}
	var snapshot Snapshot
	snapshotErr := json.Unmarshal(node.AppliedSnapshot, &snapshot)
	settings, err := nodewebsite.SettingsFromConfig(snapshot.Deployment.Config)
	if len(snapshot.Deployment.Config) != 0 && err != nil {
		return WebsitePlan{}, err
	}
	result := WebsitePlan{NodeID: id, Enabled: node.Website, Connections: []WebsiteConnectionPlan{}}
	confirmed := snapshotErr == nil && node.AppliedRevision != 0 && snapshot.Deployment.Revision == node.AppliedRevision
	result.Pending = !confirmed || node.DesiredRevision != node.AppliedRevision || snapshot.SettingsVersion != node.SettingsVersion || snapshot.TemplateVersion != node.TemplateTargetVersion
	result.Applied = !result.Pending && (settings != nil) == node.Website && node.AgentRunning
	shared := map[string]bool{}
	if settings != nil {
		result.PublicPort = settings.PublicPort
		result.UDPPort = settings.SharedUDPPort
		for _, tag := range settings.Shared {
			shared[tag] = true
		}
	}
	applied := map[uint]model.NodeInbound{}
	for _, in := range snapshot.Inbounds {
		applied[in.Id] = in
	}
	for _, in := range inbounds {
		row := websiteConnectionPlan(node, in, applied[in.Id], shared, confirmed && settings != nil && snapshot.Node.Enable)
		if result.Pending && node.Website {
			row.Reason = "pending"
		}
		result.Connections = append(result.Connections, row)
	}
	return result, nil
}

func websiteConnectionPlan(node model.Node, original, applied model.NodeInbound, shared map[string]bool, confirmedWebsite bool) WebsiteConnectionPlan {
	var options, current map[string]any
	_ = json.Unmarshal(original.Options, &options)
	_ = json.Unmarshal(applied.Options, &current)
	port, _ := options["listen_port"].(float64)
	row := WebsiteConnectionPlan{ID: original.Id, Tag: serverTag(node.Id, original.Id), Protocol: original.Type, OriginalPort: int(port), Port: int(port), Reason: "off"}
	if effective, ok := current["listen_port"].(float64); ok {
		row.Port = int(effective)
	}
	if options == nil {
		row.Reason = "unsupported"
		return row
	}
	options["type"] = original.Type
	if nodewebsite.Mode(options) == "" && !(shared[row.Tag] && nodewebsite.SharedMode(options) != "") {
		row.Reason = "unsupported"
		return row
	}
	if !confirmedWebsite || !applied.Enable || applied.Id == 0 {
		return row
	}
	row.Masked, row.Shared, row.Reason = true, shared[row.Tag], "separate"
	if row.Shared {
		row.Reason = "shared"
	}
	return row
}
