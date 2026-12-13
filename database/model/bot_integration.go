package model

// Bot integration records are independent of administrator tokens and clients.
// They contain references, credential digests and read-projection evidence only.
type BotPanelIdentity struct {
	ID        uint   `gorm:"primaryKey;autoIncrement:false" json:"-"`
	PanelID   string `gorm:"not null;uniqueIndex" json:"-"`
	CursorKey string `gorm:"not null" json:"-"`
}

type BotIntegration struct {
	ID        string `gorm:"primaryKey" json:"-"`
	Enabled   bool   `gorm:"not null" json:"-"`
	ExpiresAt int64  `gorm:"not null" json:"-"`
}

type BotCredential struct {
	Digest        string `gorm:"primaryKey" json:"-"`
	IntegrationID string `gorm:"not null;index" json:"-"`
	Revoked       bool   `gorm:"not null" json:"-"`
}

type BotGroupProfile struct {
	ID          string `gorm:"primaryKey" json:"-"`
	Name        string `gorm:"not null;uniqueIndex" json:"-"`
	Revision    int64  `gorm:"not null" json:"-"`
	Fingerprint string `gorm:"not null" json:"-"`
}

type BotIntegrationGroup struct {
	IntegrationID string `gorm:"primaryKey" json:"-"`
	ProfileID     string `gorm:"primaryKey;index" json:"-"`
}
