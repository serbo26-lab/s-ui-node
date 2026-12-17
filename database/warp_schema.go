package database

import "github.com/alireza0/s-ui/database/model"

func warpSchema() []table {
	return []table{
		{"warp_profiles", &model.WarpProfile{}, copyRows[model.WarpProfile]},
		{"warp_assignments", &model.WarpAssignment{}, copyRows[model.WarpAssignment]},
		{"warp_registrations", &model.WarpRegistration{}, copyRows[model.WarpRegistration]},
		{"warp_chains", &model.WarpChain{}, copyRows[model.WarpChain]},
	}
}
