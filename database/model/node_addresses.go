package model

import "encoding/json"

type NodeAddressPool struct {
	NodeId               uint   `json:"node_id" gorm:"primaryKey;autoIncrement:false"`
	Version              uint64 `json:"version"`
	Automatic            bool   `json:"automatic"`
	Method               string `json:"method"`
	IntervalSeconds      int64  `json:"interval_seconds"`
	PublishedIP          string `json:"published_ip"`
	CertificateIP        string `json:"-"`
	DomainGeneration     uint64 `json:"domain_generation"`
	ManagementGeneration uint64 `json:"management_generation"`
	PendingId            uint   `json:"pending_id,omitempty"`
	LastSwitchAt         int64  `json:"last_switch_at"`
	NextSwitchAt         int64  `json:"next_switch_at"`
	CheckedAt            int64  `json:"checked_at"`
	LastError            string `json:"last_error,omitempty"`
}

type NodeAddress struct {
	NodeId   uint   `json:"node_id" gorm:"primaryKey;autoIncrement:false"`
	IP       string `json:"ip" gorm:"primaryKey"`
	Position int    `json:"order"`
	Rotate   bool   `json:"rotate"`
}

type NodeAddressChange struct {
	Id                   uint   `json:"id" gorm:"primaryKey;autoIncrement"`
	NodeId               uint   `json:"node_id" gorm:"index;uniqueIndex:node_address_request"`
	RequestKey           string `json:"request_key" gorm:"uniqueIndex:node_address_request"`
	PreviousIP           string `json:"previous_ip"`
	TargetIP             string `json:"target_ip"`
	Kind                 string `json:"kind"`
	State                string `json:"state"`
	DomainGeneration     uint64 `json:"-"`
	ManagementGeneration uint64 `json:"-"`
	CreatedAt            int64  `json:"created_at"`
	CompletedAt          int64  `json:"completed_at"`
	LastError            string `json:"last_error,omitempty"`
}

type NodeAddressInventory struct {
	NodeId               uint            `json:"node_id" gorm:"primaryKey;autoIncrement:false"`
	ManagementGeneration uint64          `json:"management_generation"`
	ObservedAt           int64           `json:"observed_at"`
	Addresses            json.RawMessage `json:"addresses"`
}
