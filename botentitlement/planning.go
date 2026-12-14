package botentitlement

import (
	"math"

	"github.com/alireza0/s-ui/database/model"
)

const lastTimestamp int64 = 253402300799

func addNonnegative(left, right int64) (int64, bool) {
	if left < 0 || right < 0 || left > math.MaxInt64-right {
		return 0, false
	}
	return left + right, true
}

func afterDays(base, days int64) (int64, bool) {
	if base < 0 || base > lastTimestamp || days <= 0 || days > (lastTimestamp-base)/86400 {
		return 0, false
	}
	return base + days*86400, true
}

func restricted(value model.BotAccessControl, now int64) bool {
	return value.Known && value.Blocked && (value.BlockedUntil == nil || *value.BlockedUntil > now)
}

func snapshot(client model.Client, control model.BotAccessControl, revision, now int64) DesiredAccess {
	return DesiredAccess{Revision: revision, Enabled: client.Enable, Expiry: client.Expiry, Volume: client.Volume,
		AutoReset: client.AutoReset, ResetDays: client.ResetDays, NextReset: client.NextReset,
		ControlKnown: control.Known, Restricted: restricted(control, now), ActivationDue: control.ActivationDue}
}

func planRenewal(client model.Client, policy model.BotAccessControl, terms RenewalTerms, now int64) (model.Client, model.BotAccessControl, string) {
	if now <= 0 || client.Expiry < 0 || client.Volume < 0 || client.NodeGeneration >= math.MaxInt64 {
		return client, policy, "native_access_invalid"
	}
	expiry, ok := afterDays(max(client.Expiry, now), terms.Days)
	if !ok {
		return client, policy, "duration_overflow"
	}
	volume := int64(0)
	if terms.QuotaBytes != nil {
		volume = *terms.QuotaBytes
		if !terms.AutoReset && client.Volume != 0 {
			volume, ok = addNonnegative(client.Volume, volume)
			if !ok {
				return client, policy, "quota_overflow"
			}
		}
	}
	client.Expiry, client.Volume, client.AutoReset = expiry, volume, terms.AutoReset
	client.ResetDays, client.NextReset, client.DelayStart = 0, 0, false
	if terms.AutoReset {
		next, valid := afterDays(now, *terms.ResetDays)
		if !valid || *terms.ResetDays > math.MaxInt32 {
			return client, policy, "reset_interval_overflow"
		}
		up, upOK := addNonnegative(client.TotalUp, client.Up)
		down, downOK := addNonnegative(client.TotalDown, client.Down)
		if !upOK || !downOK {
			return client, policy, "traffic_counter_overflow"
		}
		client.TotalUp, client.TotalDown, client.Up, client.Down = up, down, 0, 0
		client.ResetDays, client.NextReset = int(*terms.ResetDays), next
	}
	switch {
	case restricted(policy, now):
		client.Enable = false
	case policy.Known:
		client.Enable = true
	}
	policy.ActivationDue = !client.Enable
	return client, policy, ""
}

func planControl(client model.Client, current model.BotAccessControl, terms ControlTerms, now int64) (model.Client, model.BotAccessControl, string) {
	if now <= 0 || client.NodeGeneration >= math.MaxInt64 || (terms.BlockedUntil != nil && (*terms.BlockedUntil <= now || *terms.BlockedUntil > lastTimestamp)) {
		return client, current, "control_period_invalid"
	}
	policy := model.BotAccessControl{SubscriptionID: current.SubscriptionID, Known: true, Blocked: terms.Blocked,
		BlockedUntil: terms.BlockedUntil, Reason: terms.Reason, ActivationDue: current.ActivationDue, UpdatedAt: now}
	if terms.Blocked {
		policy.ActivationDue = policy.ActivationDue || client.Enable
		client.Enable = false
	} else if (terms.RestoreEnabled || policy.ActivationDue) && (client.Expiry == 0 || client.Expiry > now) {
		client.Enable, policy.ActivationDue = true, false
	}
	return client, policy, ""
}
