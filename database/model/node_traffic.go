package model

// Cursor and client usage are committed together. Each node has an independent
// durable ledger, so simultaneous sessions on different nodes remain additive.
type NodeClientTraffic struct {
	NodeId   uint   `gorm:"primaryKey"`
	ClientId uint   `gorm:"primaryKey"`
	Ledger   string `gorm:"primaryKey"`
	// The first sample crossing this reset has already been split.
	SettledNS int64 `gorm:"column:settled_ns;not null;default:0"`
	Up        int64 `gorm:"not null;default:0"`
	Down      int64 `gorm:"not null;default:0"`
}
