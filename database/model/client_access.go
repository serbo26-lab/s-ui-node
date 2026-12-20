package model

import "math"

// A single charge can only increase usage. Ignore malformed negative samples,
// and saturate each direction before int64 wraps or SQLite promotes it to REAL.
func AddTraffic(total, delta int64) int64 {
	total = max(total, 0)
	return total + min(max(delta, 0), math.MaxInt64-total)
}

// Old databases may contain a NULL in one direction. Use SQLite's scalar
// MAX with two arguments so legitimate bytes in the other direction survive.
const (
	currentUp             = "MAX(COALESCE(up, 0), 0)"
	currentDown           = "MAX(COALESCE(down, 0), 0)"
	lifetimeUp            = "MAX(COALESCE(total_up, 0), 0)"
	lifetimeDown          = "MAX(COALESCE(total_down, 0), 0)"
	boundedIncrement      = " + MIN(MAX(?, 0), "
	maxTraffic            = "9223372036854775807"
	ClientAddUpSQL        = currentUp + boundedIncrement + maxTraffic + " - " + currentUp + ")"
	ClientAddDownSQL      = currentDown + boundedIncrement + maxTraffic + " - " + currentDown + ")"
	ClientAddTotalUpSQL   = lifetimeUp + boundedIncrement + maxTraffic + " - " + lifetimeUp + ")"
	ClientAddTotalDownSQL = lifetimeDown + boundedIncrement + maxTraffic + " - " + lifetimeDown + ")"
	ClientRollUpSQL       = lifetimeUp + " + MIN(" + currentUp + ", " + maxTraffic + " - " + lifetimeUp + ")"
	ClientRollDownSQL     = lifetimeDown + " + MIN(" + currentDown + ", " + maxTraffic + " - " + lifetimeDown + ")"
	ClientUsedSQL         = "(COALESCE(up, 0) > 0 OR COALESCE(down, 0) > 0)"
	StatsAddSQL           = "MAX(COALESCE(stats.traffic, 0), 0) + MIN(MAX(COALESCE(excluded.traffic, 0), 0), " + maxTraffic + " - MAX(COALESCE(stats.traffic, 0), 0))"
)

// ClientQuotaReachedSQL also selects users who need a refresh when a reset
// reopens access before the next depletion job.
const ClientQuotaReachedSQL = "(COALESCE(clients.volume, 0) > 0 AND MAX(COALESCE(clients.down, 0), 0) >= clients.volume - MAX(COALESCE(clients.up, 0), 0))"

// ClientDepletedSQL checks a client's current period, with one Unix timestamp
// parameter. Keep it aligned with HasAccessAt for reads between job runs.
// Older SQLite imports can contain NULL instead of a zero counter.
const ClientDepletedSQL = `(
 (COALESCE(clients.expiry, 0) > 0 AND clients.expiry <= ?) OR
 ` + ClientQuotaReachedSQL + ")"

// HasAccessAt excludes lifetime totals and treats the exact expiry and the
// last byte of a finite quota as boundaries. Subtract to avoid adding two
// potentially large, nonnegative counters.
func (c *Client) HasAccessAt(now int64) bool {
	return c.Enable && (c.Expiry <= 0 || c.Expiry > now) && !c.QuotaReached()
}

func (c *Client) QuotaReached() bool {
	return c.Volume > 0 && max(c.Down, 0) >= c.Volume-max(c.Up, 0)
}

// AccessChanged includes a reset or edit while the stored enable flag is
// unchanged. The core or an agent may already have excluded the user.
func (c *Client) AccessChanged(old *Client, now int64) bool {
	return c.Enable != old.Enable || c.HasAccessAt(now) != old.HasAccessAt(now)
}
