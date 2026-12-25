package model

import "net/netip"

type Settings struct {
	ID                uint           `gorm:"primaryKey;autoIncrement:false"`
	Revision          uint64         `gorm:"not null"`
	Enabled           bool           `gorm:"not null"`
	DefaultLimit      uint32         `gorm:"not null;default:0"`
	ActivitySeconds   uint32         `gorm:"not null"`
	TransitionSeconds uint32         `gorm:"not null"`
	TrustedProxies    []netip.Prefix `gorm:"serializer:json"`
}

func (Settings) TableName() string { return "ip_control_settings" }

type GroupRule struct {
	Group string `json:"group" gorm:"primaryKey"`
	Limit uint32 `json:"limit" gorm:"not null"`
}

func (GroupRule) TableName() string { return "ip_control_groups" }

type ClientRule struct {
	ClientID  uint  `gorm:"primaryKey;autoIncrement:false"`
	CreatedAt int64 `gorm:"not null;autoCreateTime:false"`
	Limit     uint32
}

func (ClientRule) TableName() string { return "ip_control_clients" }

// A missing extension preserves the previous override. A present extension
// with a null limit explicitly restores group inheritance.
type ClientPolicy struct {
	Limit *uint32 `json:"limit"`
}

const ExcessEvent = "limit_exceeded"

type Event struct {
	ID          uint64  `json:"id" gorm:"primaryKey;autoIncrement"`
	At          int64   `json:"at" gorm:"index;not null"`
	ClientID    uint    `json:"client_id,omitempty" gorm:"index"`
	CreatedAt   int64   `json:"client_created_at,omitempty" gorm:"autoCreateTime:false"`
	Code        string  `json:"code" gorm:"not null"`
	Denied      uint32  `json:"denied"`
	ActiveCount *int    `json:"active_count,omitempty"`
	Limit       *uint32 `json:"limit,omitempty"`
	Checking    *bool   `json:"checking,omitempty"`
}

func (Event) TableName() string { return "ip_control_events" }

// Excess preserves the last fully confirmed and applied excess independently of
// the rolling event journal. There is at most one row per client identity.
type Excess struct {
	ClientID       uint  `gorm:"primaryKey;autoIncrement:false"`
	CreatedAt      int64 `gorm:"not null;autoCreateTime:false"`
	LastExceededAt int64 `gorm:"not null"`
	Active         bool  `gorm:"not null"`
}

func (Excess) TableName() string { return "ip_control_excess" }
