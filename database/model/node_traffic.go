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

	// Accepted bytes waiting for the next batch of historical chart rows.
	// Quota resets must leave both these values and the ledger cursor intact.
	ChartAt   int64  `gorm:"not null;default:0;index:idx_pending_node_charts,where:chart_at > 0"`
	ChartTag  string `gorm:"not null;default:''"`
	ChartUp   int64  `gorm:"not null;default:0"`
	ChartDown int64  `gorm:"not null;default:0"`
}
