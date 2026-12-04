package nodes

import (
	"encoding/json"
	"errors"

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
		if err := publishWebsiteInbound(in, options, *settings); err != nil {
			return err
		}
		tag, _ := options["tag"].(string)
		settings.Shared = append(settings.Shared, tag)
		in.Options, err = json.Marshal(options)
		if err != nil {
			return err
		}
	}
	return nil
}
