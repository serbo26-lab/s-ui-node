package botintegration

import (
	"time"

	"github.com/alireza0/s-ui/subscriptionurl"
)

const (
	ListSubscriptions = "subscriptions.list"
	GetSubscription   = "subscriptions.get"
)

type SubscriptionSummary struct {
	ID              string     `json:"id"`
	CustomerRef     string     `json:"customer_ref"`
	DisplayName     string     `json:"display_name"`
	AccessProfileID string     `json:"access_profile_id"`
	Revision        int64      `json:"revision"`
	Kind            string     `json:"kind"`
	Enabled         bool       `json:"enabled"`
	ExpiresAt       *time.Time `json:"expires_at"`
	AccessState     string     `json:"access_state"`
}

type SubscriptionPage struct {
	Items      []SubscriptionSummary `json:"items"`
	NextCursor *string               `json:"next_cursor"`
}

type Usage struct {
	UpBytes      *int64     `json:"up_bytes"`
	DownBytes    *int64     `json:"down_bytes"`
	QuotaBytes   *int64     `json:"quota_bytes"`
	MeasuredAt   *time.Time `json:"measured_at"`
	Availability string     `json:"availability"`
}

type ResetState struct {
	IntervalDays *int64     `json:"interval_days"`
	NextAt       *time.Time `json:"next_at"`
}

type Subscription struct {
	SubscriptionSummary
	Usage Usage                 `json:"usage"`
	Reset ResetState            `json:"reset"`
	Links subscriptionurl.Links `json:"links"`
}

func (Subscription) String() string   { return "subscription detail [redacted]" }
func (Subscription) GoString() string { return "subscription detail [redacted]" }
