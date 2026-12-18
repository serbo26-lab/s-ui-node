package model

// ClientQuotaReachedSQL also selects users who need a refresh when a reset
// reopens access before the next depletion job.
const ClientQuotaReachedSQL = "(COALESCE(clients.volume, 0) > 0 AND COALESCE(clients.down, 0) >= clients.volume - COALESCE(clients.up, 0))"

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
	return c.Volume > 0 && c.Down >= c.Volume-c.Up
}

// AccessChanged includes a reset or edit while the stored enable flag is
// unchanged. The core or an agent may already have excluded the user.
func (c *Client) AccessChanged(old *Client, now int64) bool {
	return c.Enable != old.Enable || c.HasAccessAt(now) != old.HasAccessAt(now)
}
