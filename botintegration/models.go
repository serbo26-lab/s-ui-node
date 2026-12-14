// Package botintegration exposes explicitly enrolled, safe read projections.
// It never renders subscriptions, modifies native groups or reconciles nodes.
package botintegration

import "errors"

var (
	ErrUnauthorized = errors.New("integration_unauthorized")
	ErrUnavailable  = errors.New("resource_unavailable")
	ErrInput        = errors.New("invalid_request")
	ErrProjection   = errors.New("projection_unavailable")
)

const (
	ListGroups = "access_profiles.list"
	GetGroup   = "access_profiles.get"
)

type Capabilities struct {
	ContractVersion string   `json:"contract_version"`
	PanelID         string   `json:"panel_id"`
	Commands        []string `json:"commands"`
	LinkFormats     []string `json:"link_formats"`
	MaxPageSize     int      `json:"max_page_size"`
	SupportedReads  []string `json:"supported_reads"`
}

type Locations struct {
	Count        *int64 `json:"count"`
	Availability string `json:"availability"`
}

type IPLimit struct {
	Mode  string  `json:"mode"`
	Limit *uint32 `json:"limit"`
}

type Profile struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Revision  int64     `json:"revision"`
	Enabled   bool      `json:"enabled"`
	Locations Locations `json:"locations"`
	IPLimit   IPLimit   `json:"ip_limit"`
}

type Page struct {
	Items      []Profile `json:"items"`
	NextCursor *string   `json:"next_cursor"`
}

type IssuedCredential struct {
	PanelID       string `json:"panel_id"`
	IntegrationID string `json:"integration_id"`
	Token         string `json:"token"`
	CredentialID  string `json:"credential_id"`
}
