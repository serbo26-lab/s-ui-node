package model

// SubscriptionFetch is the last successful issued configuration, not an access
// log. The current client identity protects reused IDs.
type SubscriptionFetch struct {
	ClientID      uint   `gorm:"primaryKey;autoIncrement:false"`
	Format        string `gorm:"primaryKey"`
	CreatedAt     int64  `gorm:"not null;autoCreateTime:false"`
	LastFetchedAt int64  `gorm:"not null"`
}

// These names are the native delivery formats, not application names.
const (
	SubscriptionPlain        = "plain"
	SubscriptionHapp         = "happ"
	SubscriptionClash        = "clash"
	SubscriptionJSON         = "json"
	SubscriptionShadowrocket = "shadowrocket"
)

func SubscriptionFormats() []string {
	return []string{SubscriptionPlain, SubscriptionHapp, SubscriptionClash, SubscriptionJSON, SubscriptionShadowrocket}
}
