package service

import (
	"bytes"
	"encoding/json"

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

// Only generated local links belong to an inbound. A subscription or
// external link may have the very same remark. A nil inbound removes it.
func updateInboundLinks(client *model.Client, inbound *model.Inbound, hostname, oldTag string, prefix bool) error {
	rows, err := decodeClientLinks(client.Links)
	if err != nil {
		return err
	}
	updated := make([]map[string]string, 0, len(rows))
	if inbound != nil {
		for _, uri := range util.LinkGenerator(client.Config, inbound, hostname, linkRemark(prefix, client.Remark)) {
			updated = append(updated, map[string]string{"remark": inbound.Tag, "type": "local", "uri": uri})
		}
	}
	for _, row := range rows {
		tag := row["remark"]
		if row["type"] == "local" && ((oldTag != "" && tag == oldTag) || (inbound != nil && tag == inbound.Tag)) {
			continue
		}
		updated = append(updated, row)
	}
	client.Links, err = json.MarshalIndent(updated, "", "  ")
	return err
}
