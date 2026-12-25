package database

import (
	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

func warpSchema() []table {
	return []table{
		{"warp_profiles", &model.WarpProfile{}, copyRows[model.WarpProfile]},
		{"warp_provider_states", &model.WarpProviderState{}, copyRows[model.WarpProviderState]},
		{"warp_assignments", &model.WarpAssignment{}, copyWarpRows[model.WarpAssignment]("clients", "warp_profiles")},
		// Registrations still belong to a client after the profile is deleted.
		{"warp_registrations", &model.WarpRegistration{}, copyWarpRows[model.WarpRegistration]("clients")},
		{"warp_pending_revocations", &model.WarpPendingRevocation{}, copyRows[model.WarpPendingRevocation]},
		{"warp_inbound_chains", &model.WarpInboundChain{}, copyWarpRows[model.WarpInboundChain]("inbounds", "warp_profiles")},
		{"warp_chains", &model.WarpChain{}, copyWarpRows[model.WarpChain]("nodes", "warp_profiles")},
	}
}

// Backup copies whole tables in schema order. If a parent table was excluded
// or empty, never read its dependent credentials into the exported database.
func copyWarpRows[T any](parents ...string) func(*gorm.DB, *gorm.DB) error {
	return func(src, dst *gorm.DB) error {
		for _, parent := range parents {
			var present int64
			if err := dst.Table(parent).Select("1").Limit(1).Scan(&present).Error; err != nil || present == 0 {
				return err
			}
		}
		return copyRows[T](src, dst)
	}
}
