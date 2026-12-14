package model

// BotSubscriptionBinding is explicit operator evidence, not a parsed description.
// ClientID becomes null on native deletion; the historical owner is retained.
type BotSubscriptionBinding struct {
	ID            string `gorm:"primaryKey" json:"-"`
	IntegrationID string `gorm:"not null;index:idx_bot_owner,priority:1" json:"-"`
	CustomerRef   string `gorm:"not null;index:idx_bot_owner,priority:2" json:"-"`
	ClientID      *uint  `gorm:"uniqueIndex" json:"-"`
	ProfileID     string `gorm:"not null" json:"-"`
	Kind          string `gorm:"not null;check:kind IN ('paid','trial')" json:"-"`
	Label         string `gorm:"not null;default:''" json:"-"`
	CreatedAt     int64  `gorm:"not null;autoCreateTime:false;check:created_at > 0" json:"-"`
	RevokedAt     *int64 `json:"-"`
	RetiredAt     *int64 `gorm:"check:(client_id IS NULL) = (retired_at IS NOT NULL)" json:"-"`
}

// BotClientRevision records native desired-access changes, never traffic samples.
type BotClientRevision struct {
	SubscriptionID string `gorm:"primaryKey" json:"-"`
	Revision       int64  `gorm:"not null;check:typeof(revision)='integer' AND revision > 0" json:"-"`
}
