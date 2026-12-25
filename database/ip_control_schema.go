package database

import (
	ipmodel "github.com/alireza0/s-ui/antiabuse/model"
	"gorm.io/gorm"
)

func ipControlSchema() []table {
	return []table{
		{"ip_control_settings", &ipmodel.Settings{}, copyRows[ipmodel.Settings]},
		{"ip_control_groups", &ipmodel.GroupRule{}, copyRows[ipmodel.GroupRule]},
		{"ip_control_clients", &ipmodel.ClientRule{}, copyRows[ipmodel.ClientRule]},
		{"ip_control_events", &ipmodel.Event{}, copyRows[ipmodel.Event]},
		{"ip_control_excess", &ipmodel.Excess{}, copyRows[ipmodel.Excess]},
	}
}

// Older versions recorded admission changes only after the rules had been
// applied. Recover the last known positive denial and whether it was released.
// Journal retention may have removed earlier events; do not invent their time.
// Existing durable records always win, including records restored from backup.
func backfillIPExcess(db *gorm.DB) error {
	return db.Exec(`WITH admission AS (
		SELECT e.id, e.client_id, e.created_at, e.at, e.denied,
			MAX(CASE WHEN e.denied > 0 THEN e.id END) OVER (PARTITION BY e.client_id, e.created_at) AS positive_id,
			MAX(e.id) OVER (PARTITION BY e.client_id, e.created_at) AS latest_id
		FROM ip_control_events e JOIN clients c ON c.id = e.client_id AND c.created_at = e.created_at
		WHERE e.code IN ('admission_changed', 'limit_exceeded')
	)
	INSERT OR IGNORE INTO ip_control_excess (client_id, created_at, last_exceeded_at, active)
	SELECT a.client_id, a.created_at, p.at, a.denied > 0
	FROM admission a JOIN admission p ON p.id = a.positive_id
	WHERE a.id = a.latest_id`).Error
}
