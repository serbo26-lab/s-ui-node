package botintegration

import (
	"time"

	"github.com/alireza0/s-ui/subscriptionurl"
)

// subscriptionRow is an owner-filtered SQL projection, never a native full card.
type subscriptionRow struct {
	ID, CustomerRef, ProfileID, Kind, Label, ProfileName string
	CreatedAt                                            int64
	Revision                                             *int64
	Enable, DelayStart, AutoReset                        bool
	Expiry, ResetDays, NextReset                         int64
	Up, Down, Volume                                     *int64
	ClientName                                           string
}

func optionalTime(value int64) (*time.Time, error) {
	if value < 0 || value > 253402300799 { // RFC3339 maximum, not a local clock limit.
		return nil, ErrProjection
	}
	if value == 0 {
		return nil, nil
	}
	result := time.Unix(value, 0).UTC()
	return &result, nil
}

func summarize(row subscriptionRow, now int64) (SubscriptionSummary, error) {
	if row.Revision == nil || *row.Revision < 1 || (row.Kind != "paid" && row.Kind != "trial") {
		return SubscriptionSummary{}, ErrProjection
	}
	label := row.Label
	if label == "" {
		label = row.ProfileName
	}
	if !validLabel(label) {
		return SubscriptionSummary{}, ErrProjection
	}
	expiry, err := optionalTime(row.Expiry)
	if err != nil {
		return SubscriptionSummary{}, err
	}
	state := "active"
	switch {
	case !row.Enable:
		state = "disabled"
	case row.Expiry > 0 && row.Expiry <= now:
		state = "expired"
	case row.DelayStart:
		state = "pending"
	}
	return SubscriptionSummary{ID: row.ID, CustomerRef: row.CustomerRef, DisplayName: label,
		AccessProfileID: row.ProfileID, Revision: *row.Revision, Kind: row.Kind,
		Enabled: row.Enable, ExpiresAt: expiry, AccessState: state}, nil
}

func observedUsage(row subscriptionRow) Usage {
	// Native up/down are current-period samples, without a measurement timestamp.
	// A SQL read timestamp is not their measurement time; online_at is not one either.
	if row.Up == nil || row.Down == nil || row.Volume == nil || *row.Up < 0 || *row.Down < 0 || *row.Volume < 0 {
		return Usage{Availability: "unavailable"}
	}
	usage := Usage{UpBytes: row.Up, DownBytes: row.Down, Availability: "stale"}
	if *row.Volume > 0 {
		usage.QuotaBytes = row.Volume
	}
	return usage
}

func detail(row subscriptionRow, now int64, publicURI string) (Subscription, error) {
	summary, err := summarize(row, now)
	if err != nil {
		return Subscription{}, err
	}
	reset := ResetState{}
	if row.AutoReset {
		if row.ResetDays <= 0 {
			return Subscription{}, ErrProjection
		}
		reset.IntervalDays = &row.ResetDays
		reset.NextAt, err = optionalTime(row.NextReset)
		if err != nil {
			return Subscription{}, err
		}
	}
	return Subscription{SubscriptionSummary: summary, Usage: observedUsage(row), Reset: reset,
		Links: subscriptionurl.Build(publicURI, row.ClientName)}, nil
}
