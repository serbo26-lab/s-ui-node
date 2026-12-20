package nodeagent

import "github.com/alireza0/s-ui/database/model"

const TrafficReceiptHeader = "SUI-Traffic-Receipt"

// A committed poll is acknowledged on the next ordinary GET. Never use a
// timestamp to drop unconfirmed usage. An out-of-order or lost receipt simply
// leaves the bounded history in place. The receipt is not a credential.
func (r *CoreRuntime) acknowledgeUsage(receipt string) {
	if r.usageReceipt == nil || receipt != r.usageReceipt.Receipt {
		return
	}
	for id, before := range r.usageReceipt.Users {
		h := r.usageHistory[id]
		if len(h) < 2 {
			continue
		}
		now := r.traffic.Users[id]
		r.usageHistory[id] = collapseAcknowledged(h, now.Up-before.Up, now.Down-before.Down)
	}
	r.usageReceipt = nil
}

// A sample may already have rolled into a larger window. Retain the whole
// window containing the first unacknowledged byte in either direction.
func collapseAcknowledged(h model.UsageHistory, keepUp, keepDown int64) model.UsageHistory {
	end := len(h)
	for end > 0 && (keepUp > 0 || keepDown > 0) {
		end--
		keepUp -= h[end].Up
		keepDown -= h[end].Down
	}
	if end < 2 {
		return h
	}
	first := h[0]
	for _, w := range h[1:end] {
		first.First, first.Last = min(first.First, w.First), max(first.Last, w.Last)
		first.Up += w.Up
		first.Down += w.Down
	}
	out := make(model.UsageHistory, 1, len(h)-end+1)
	out[0] = first
	return append(out, h[end:]...)
}
