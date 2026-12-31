package nodes

import (
	"errors"
	"fmt"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/logger"
	"github.com/alireza0/s-ui/nodeagent"
	"github.com/gofrs/uuid/v5"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var errTrafficAccounting = errors.New("traffic_accounting_failed")

func clientTrafficID(client model.Client) string {
	return fmt.Sprintf("%d:%d", client.Id, client.CreatedAt)
}

type usageDelivery struct {
	started   time.Time
	pending   map[string]int64
	cuts      map[string]nodeagent.TrafficCut
	uncertain int
	deferred  bool
	received  time.Time
	traffic   TrafficConfig
	rollover  []model.Stats
}

// Never reset these cursors when resetting a client's quota: an unchanged
// cumulative agent sample must not charge the previous period a second time.
func newUsageDelivery(observed time.Time, traffic TrafficConfig) *usageDelivery {
	received := time.Now()
	if received.Before(observed) {
		received = observed
	}
	return &usageDelivery{started: observed, received: received, traffic: traffic}
}

func (d *usageDelivery) store(db *gorm.DB, node model.Node, sample *nodeagent.TrafficSample) error {
	d.deferred, d.uncertain = true, 0
	if d.received.IsZero() {
		d.received = d.started
	}
	if sample == nil || len(sample.Users) == 0 {
		return nil
	}
	if id, err := uuid.FromString(sample.Process); err != nil || id == uuid.Nil {
		return nil
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		var current model.Node
		found := tx.Where("id = ? AND address = ? AND control_epoch = ? AND management_generation = ?", node.Id, node.Address, node.ControlEpoch, node.ManagementGeneration).Find(&current)
		if found.Error != nil || found.RowsAffected == 0 {
			return found.Error
		}
		if d.traffic.Enabled {
			enabled, err := database.TrafficHistoryEnabled(tx)
			if err != nil {
				return err
			}
			d.traffic.Enabled = enabled
		}
		// Revoked sessions may still report final usage, without regaining access.
		clients, err := accountingClients(tx, current, true)
		if err != nil {
			return err
		}
		return d.chargeClients(tx, current.Id, clients, sample)
	})
	if err == nil && d.uncertain > 0 && logger.GetLogger() != nil {
		logger.Warningf("remote traffic period uncertain for %d accounts, unclassified bytes included only in lifetime totals", d.uncertain)
	}
	return err
}

func (d *usageDelivery) chargeClients(tx *gorm.DB, nodeID uint, clients []model.Client, sample *nodeagent.TrafficSample) error {
	d.deferred = false
	d.rollover = d.rollover[:0]
	for _, client := range clients {
		key := clientTrafficID(client)
		usage, ok := sample.Users[key]
		if !ok || usage.Up < 0 || usage.Down < 0 {
			continue
		}
		// A successful write can return after its recipient already read the
		// bytes. Wait for writes started in an earlier period before splitting.
		if pending := sample.PendingSince[key]; pending > 0 && pending < client.UsageStartNS {
			d.deferred = true
			continue
		}
		if err := d.charge(tx, nodeID, client, sample.Process, usage); err != nil {
			return err
		}
	}
	return saveTrafficRows(tx, d.rollover)
}

func (d *usageDelivery) charge(tx *gorm.DB, nodeID uint, client model.Client, ledger string, usage nodeagent.UserTraffic) error {
	// Never settle a request started before a concurrent reset. A cumulative
	// poll after the scheduled job will include both sides of the boundary.
	if d.started.UnixNano() < client.UsageStartNS || resetPending(client, d.received) {
		d.deferred = true
		return nil
	}
	previous, err := loadOrCreateTrafficCursor(tx, nodeID, client.Id, ledger, usage)
	if err != nil || previous == nil {
		return err
	}
	if previous.Up < 0 || previous.Down < 0 {
		return errTrafficAccounting
	}
	if usage.Up < previous.Up || usage.Down < previous.Down {
		return nil
	}
	up, down := usage.Up-previous.Up, usage.Down-previous.Down
	if up == 0 && down == 0 {
		if previous.SettledNS != client.UsageStartNS {
			return tx.Model(previous).Update("settled_ns", client.UsageStartNS).Error
		}
		return nil
	}
	closed, ready := d.closedPart(client, *previous, usage)
	if !ready {
		d.deferred = true
		return nil
	}
	update := map[string]any{"up": usage.Up, "down": usage.Down, "settled_ns": client.UsageStartNS}
	if d.traffic.Enabled {
		d.bufferChart(update, *previous, client.Name, up, down)
	}
	if err := tx.Model(previous).Updates(update).Error; err != nil {
		return err
	}
	return d.saveSplit(tx, client, usage, up, down, closed)
}

// Store only the newly accepted increment, in the existing cursor UPDATE.
// A quota cut changes how bytes are billed, not how much traffic was observed.
func (d *usageDelivery) bufferChart(update map[string]any, prev model.NodeClientTraffic, tag string, up, down int64) {
	at := trafficBucket(d.received, d.traffic.BucketSeconds)
	if prev.ChartAt == at && prev.ChartTag == tag {
		up = model.AddTraffic(prev.ChartUp, up)
		down = model.AddTraffic(prev.ChartDown, down)
	} else {
		if prev.ChartAt > 0 {
			// The minute job may not have run yet at a bucket boundary or rename.
			d.rollover = appendTrafficRows(d.rollover, "node_user", prev.ChartTag, prev.ChartAt, prev.ChartUp, prev.ChartDown)
		}
		update["chart_at"], update["chart_tag"] = at, tag
	}
	update["chart_up"], update["chart_down"] = up, down
}

func (d *usageDelivery) saveSplit(tx *gorm.DB, client model.Client, usage nodeagent.UserTraffic, up, down int64, closed nodeagent.TrafficCut) error {
	updates := map[string]any{
		"up":   gorm.Expr(model.ClientAddUpSQL, up-closed.Up),
		"down": gorm.Expr(model.ClientAddDownSQL, down-closed.Down),
	}
	if closed.Up > 0 || closed.Down > 0 {
		updates["total_up"] = gorm.Expr(model.ClientAddTotalUpSQL, closed.Up)
		updates["total_down"] = gorm.Expr(model.ClientAddTotalDownSQL, closed.Down)
		if closed.Uncertain {
			d.uncertain++
		}
	}
	if usage.At >= client.CreatedAt && usage.At > 0 && usage.At <= d.received.Add(5*time.Minute).Unix() {
		updates["online_at"] = gorm.Expr("MAX(COALESCE(online_at, 0), ?)", min(usage.At, d.received.Unix()))
	}
	return tx.Model(&model.Client{}).Where("id = ?", client.Id).Updates(updates).Error
}

func resetPending(c model.Client, observed time.Time) bool {
	return c.AutoReset && !c.DelayStart && c.ResetDays > 0 && c.NextReset > 0 && observed.Unix() >= c.NextReset
}

func (d usageDelivery) closedPart(c model.Client, previous model.NodeClientTraffic, usage nodeagent.UserTraffic) (nodeagent.TrafficCut, bool) {
	start := c.UsageStartNS
	// Even after a zero delta, a legacy collector can flush older activity.
	// An activity second strictly before the boundary is unambiguous.
	if usage.At > 0 && usage.At < start/int64(time.Second) {
		return nodeagent.TrafficCut{Up: usage.Up - previous.Up, Down: usage.Down - previous.Down}, true
	}
	if start == 0 || previous.SettledNS == start {
		return nodeagent.TrafficCut{}, true
	}
	// Legacy agents cannot distinguish a mixed pre/post-reset increment.
	// Retain the entire first increment without debiting a new allowance.
	if d.pending == nil {
		return nodeagent.TrafficCut{Up: usage.Up - previous.Up, Down: usage.Down - previous.Down, Uncertain: true}, true
	}
	key := clientTrafficID(c)
	cut, ok := d.cuts[key]
	if !ok || cut.StartNS != start || cut.Up < 0 || cut.Down < 0 {
		d.pending[key] = start
		return nodeagent.TrafficCut{}, false
	}
	// A later sample may already have advanced the cursor while we
	// requested the prefix. Never debit bytes outside this snapshot.
	cut.Up = max(0, min(cut.Up, usage.Up)-previous.Up)
	cut.Down = max(0, min(cut.Down, usage.Down)-previous.Down)
	return cut, true
}

func loadOrCreateTrafficCursor(tx *gorm.DB, nodeID, clientID uint, ledger string, usage nodeagent.UserTraffic) (*model.NodeClientTraffic, error) {
	previous := model.NodeClientTraffic{NodeId: nodeID, ClientId: clientID, Ledger: ledger}
	err := tx.First(&previous, "node_id = ? AND client_id = ? AND ledger = ?", nodeID, clientID, ledger).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if usage.Up == 0 && usage.Down == 0 {
			return nil, nil
		}
		if err = tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&previous).Error; err != nil {
			return nil, err
		}
		if err = tx.First(&previous, "node_id = ? AND client_id = ? AND ledger = ?", nodeID, clientID, ledger).Error; err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	return &previous, nil
}
