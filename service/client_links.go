package service

import (
	"bytes"
	"encoding/json"
	"slices"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/util"
	"github.com/alireza0/s-ui/util/common"
)

func nullClientLinks(raw json.RawMessage) bool {
	return len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

func decodeClientLinks(raw json.RawMessage) ([]map[string]string, error) {
	if nullClientLinks(raw) {
		return nil, nil
	}
	var rows []map[string]string
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, err
	}
	for _, row := range rows {
		if row["type"] == "" || row["uri"] == "" {
			return nil, common.NewError("invalid links")
		}
	}
	return rows, nil
}

// Keep the first matching position for replacement. Newly assigned
// listeners follow the other local links, as they do in client.Inbounds.
func removeInboundLinks(rows []map[string]string, inbound *model.Inbound, oldTag string) ([]map[string]string, int) {
	kept := make([]map[string]string, 0, len(rows))
	position, localEnd := -1, 0
	for _, row := range rows {
		local := row["type"] == "local"
		tag := row["remark"]
		matches := (oldTag != "" && tag == oldTag) || (inbound != nil && tag == inbound.Tag)
		if local && matches {
			if position < 0 {
				position = len(kept)
			}
			continue
		}
		kept = append(kept, row)
		if local {
			localEnd = len(kept)
		}
	}
	if position < 0 {
		position = localEnd
	}
	return kept, position
}

// Only generated local links belong to an inbound. A subscription or
// external link may have the very same remark. A nil inbound removes it.
func updateInboundLinks(client *model.Client, inbound *model.Inbound, hostname, oldTag string, prefix bool) error {
	rows, err := decodeClientLinks(client.Links)
	if err != nil {
		return err
	}
	updated, position := removeInboundLinks(rows, inbound, oldTag)
	if inbound != nil {
		var replacements []map[string]string
		for _, uri := range util.LinkGenerator(client.Config, inbound, hostname, linkRemark(prefix, client.Remark)) {
			replacements = append(replacements, map[string]string{"remark": inbound.Tag, "type": "local", "uri": uri})
		}
		updated = slices.Insert(updated, position, replacements...)
	}
	client.Links, err = json.MarshalIndent(updated, "", "  ")
	return err
}
