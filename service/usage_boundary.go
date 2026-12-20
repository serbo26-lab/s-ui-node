package service

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/alireza0/s-ui/database/model"
)

// Bulk edits overlay the stored card. An omitted counter alone does not
// request a reset. Full edits retain the legacy zero-pair convention.
func (r configSave) resetsLocalUsage() bool {
	if r.object != "clients" {
		return false
	}
	switch r.action {
	case "edit":
		var client model.Client
		return json.Unmarshal(r.data, &client) == nil && resetsUsage(&client)
	case "editbulk":
		type counters struct {
			Up              *int64 `json:"up"`
			Down            *int64 `json:"down"`
			PreserveTraffic bool   `json:"preserveTraffic"`
		}
		var patch []counters
		if json.Unmarshal(r.data, &patch) != nil {
			return false
		}
		return slices.ContainsFunc(patch, func(row counters) bool {
			return !row.PreserveTraffic && (row.Up != nil || row.Down != nil) &&
				(row.Up == nil || *row.Up == 0) && (row.Down == nil || *row.Down == 0)
		})
	}
	return false
}

// The caller holds lifecycleMu so a stop cannot detach the tracker before
// its final sample is committed. saveTrackerStats owns a separate transaction and
// retains a failed sample for retry. Never advance the period on failure.
func flushLocalUsage() error {
	settings := SettingService{}
	age, err := settings.GetTrafficAge()
	if err != nil {
		return err
	}
	bucket, err := settings.GetStatsBucketSeconds()
	if err != nil {
		return err
	}
	return saveTrackerStats(currentTracker(), age > 0, bucket, false)
}

func scheduledUsageStart(client *model.Client, now int64) int64 {
	start := client.NextReset
	if start <= 0 {
		start = now
	} else if days := int64(client.ResetDays); days > 0 && days <= (now-start)/86400 {
		start = now - (now-start)%(days*86400)
	}
	return max(client.UsageStartNS, time.Unix(start, 0).UnixNano())
}
