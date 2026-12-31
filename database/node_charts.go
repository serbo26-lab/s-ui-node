package database

import (
	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

// A settings save can turn off history while the collectors are still running.
// Check under the same write lock that protects their chart updates.
func TrafficHistoryEnabled(tx *gorm.DB) (bool, error) {
	var disabled int
	err := tx.Raw("SELECT EXISTS(SELECT 1 FROM settings WHERE key='trafficAge' AND value='0')").Scan(&disabled).Error
	return disabled == 0, err
}

// FlushNodeCharts runs in the caller's write transaction. Each direction is
// inserted in one statement, even for clients using multiple nodes. A failed
// insert or clear rolls back the batch and leaves the cursor deltas for retry.
func FlushNodeCharts(tx *gorm.DB) error {
	var pending int
	if err := tx.Raw("SELECT EXISTS(SELECT 1 FROM node_client_traffics WHERE chart_at > 0)").Scan(&pending).Error; err != nil || pending == 0 {
		return err
	}
	const insert = "INSERT INTO stats(date_time,resource,tag,direction,traffic) "
	const merge = " ON CONFLICT(resource,tag,date_time,direction) DO UPDATE SET traffic=" + model.StatsAddSQL
	for _, query := range []string{
		insert + "SELECT chart_at,'node_user',chart_tag,1,chart_up FROM node_client_traffics WHERE chart_at > 0 AND chart_up > 0" + merge,
		insert + "SELECT chart_at,'node_user',chart_tag,0,chart_down FROM node_client_traffics WHERE chart_at > 0 AND chart_down > 0" + merge,
	} {
		if err := tx.Exec(query).Error; err != nil {
			return err
		}
	}
	return ClearPendingNodeCharts(tx)
}

// Excluding history must preserve the cumulative counters that prevent replay.
func ClearPendingNodeCharts(tx *gorm.DB) error {
	return tx.Model(&model.NodeClientTraffic{}).Where("chart_at > 0").Updates(map[string]any{
		"chart_at": 0, "chart_tag": "", "chart_up": 0, "chart_down": 0,
	}).Error
}
