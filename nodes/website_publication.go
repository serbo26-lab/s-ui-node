package nodes

import (
	"encoding/json"
	"errors"
	"maps"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodewebsite"
	"gorm.io/gorm"
)

func projectWebsiteSharing(tx *gorm.DB, node model.Node, snapshot *Snapshot, server []any, settings *nodewebsite.Settings) error {
	port, udpPort, keys, err := websiteSharing(tx, node)
	if err != nil {
		return err
	}
	settings.PublicPort = port
	settings.SharedUDPPort = udpPort
	for index := range snapshot.Inbounds {
		in := &snapshot.Inbounds[index]
		if !keys[in.ConnectionKey] {
			continue
		}
		options, ok := server[index].(map[string]any)
		if !ok || nodewebsite.SharedMode(options) == "" {
			return errors.New("node_website_shared_unsupported")
		}
		publicPort := port
		if in.Type == "hysteria2" {
			publicPort = udpPort
		}
		nodewebsite.ProjectShared(options, publicPort)
		if err := publishSharedWebsiteInbound(in, options, *settings); err != nil {
			return err
		}
		tag, _ := options["tag"].(string)
		settings.Shared = append(settings.Shared, tag)
	}
	return nil
}

func publishSharedWebsiteInbound(in *model.NodeInbound, options map[string]any, settings nodewebsite.Settings) error {
	publication := maps.Clone(options)
	if in.Type == "shadowtls" {
		// Runtime detours use server tags; subscriptions resolve logical keys.
		var original struct {
			Detour string `json:"detour"`
		}
		if err := json.Unmarshal(in.Options, &original); err != nil {
			return err
		}
		publication["detour"] = original.Detour
	}
	return publishWebsiteInbound(in, publication, settings)
}
