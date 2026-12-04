package nodewebsite

import "strings"

// ErrorCode projects a fixed public code; nginx output, paths and certificates
// stay in the node's private journal rather than an API error response.
func ErrorCode(err error) string {
	if err == nil {
		return ""
	}
	for _, suffix := range []string{"domain_invalid", "certificate_required", "certificate_unavailable", "certificate_invalid",
		"state_required", "nginx_missing", "nginx_config_invalid", "nginx_start_failed", "nginx_reload_failed",
		"nginx_not_ready", "nginx_stop_failed", "port_conflict", "inbound_invalid", "listener_invalid", "listener_conflict", "transport_path_invalid", "shared_invalid", "shared_unsupported", "route_conflict", "managed_configuration"} {
		code := "node_website_" + suffix
		if strings.Contains(err.Error(), code) {
			return code
		}
	}
	return ""
}
