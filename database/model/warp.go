package model

import "encoding/json"

// These tables describe client subscriptions. They never enter the server's
// endpoints, routes or runtime configuration.
type WarpProfile struct {
	ID      uint            `json:"id" gorm:"primaryKey"`
	Tag     string          `json:"tag" gorm:"uniqueIndex;not null"`
	Options json.RawMessage `json:"options" gorm:"not null"`
}

type WarpAssignment struct {
	Cursor uint `json:"-" gorm:"index"`
	Slot   uint `json:"-"`
	Manual bool `json:"-"`
	Retry  bool `json:"-"`

	ClientID  uint `gorm:"primaryKey;autoIncrement:false"`
	ProfileID uint `gorm:"primaryKey;autoIncrement:false;index"`
}

type WarpProviderState struct {
	ID         uint   `gorm:"primaryKey;autoIncrement:false"`
	ByIP       bool   `json:"-"`
	FixedCount uint32 `json:"-" gorm:"not null;default:1"`
	RetryAfter int64  `json:"-"`
}

type WarpChain struct {
	ProfileID uint `json:"profile_id" gorm:"primaryKey;autoIncrement:false"`
	NodeID    uint `json:"node_id" gorm:"primaryKey;autoIncrement:false;index"`
}

type WarpInboundChain struct {
	ProfileID uint `json:"profile_id" gorm:"primaryKey;autoIncrement:false"`
	InboundID uint `json:"inbound_id" gorm:"primaryKey;autoIncrement:false;index"`
}

// Only the dedicated administrator detail endpoint reads credentials.
// Owner creation time protects a restored installation against recycled IDs.
type WarpRegistration struct {
	Action      string `json:"action,omitempty" gorm:"not null;default:'';index"`
	RevokeAfter int64  `json:"revoke_after,omitempty" gorm:"not null;default:0"`
	ProfileID   uint   `json:"profile_id" gorm:"primaryKey;autoIncrement:false"`

	ClientID     uint            `json:"-" gorm:"primaryKey;autoIncrement:false"`
	Number       uint            `json:"number" gorm:"primaryKey;autoIncrement:false"`
	OwnerCreated int64           `json:"-"`
	Error        string          `json:"error,omitempty"`
	Data         json.RawMessage `json:"-"`
}

// WarpPendingRevocation preserves only the provider identity needed to finish
// an already queued revocation after its client is deleted. No reusable slot
// or subscription material belongs to this queue.
type WarpPendingRevocation struct {
	ID          string `json:"-" gorm:"primaryKey"`
	DeviceID    string `json:"-"`
	Token       string `json:"-"`
	RevokeAfter int64  `json:"-" gorm:"not null;default:0;index"`
}
