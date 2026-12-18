package service

import (
	"net"
	"strings"

	"github.com/alireza0/s-ui/util/common"
)

// DefaultTrustedProxies is what the panel believes X-Forwarded-* headers from
// when the operator has named nothing else: a reverse proxy on the same host.
//
// It used to be every private range as well. Any peer on the LAN, the VPC, a
// container network, or behind an L4 proxy or NAT with a private egress could
// then send a new X-Forwarded-For with every login attempt, and the limiter,
// which counts per address, never locked it out. A proxy elsewhere has to be
// named in the trustedProxies setting.
const DefaultTrustedProxies = "127.0.0.0/8,::1/128"

// ParseTrustedProxies reads the trustedProxies setting: addresses or CIDR
// ranges, separated by commas, spaces or new lines. A bare address stands for
// itself alone. An empty value trusts no proxy at all.
func ParseTrustedProxies(value string) ([]*net.IPNet, error) {
	fields := strings.FieldsFunc(value, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
	nets := make([]*net.IPNet, 0, len(fields))
	for _, field := range fields {
		n, err := parseTrustedProxy(field)
		if err != nil {
			return nil, err
		}
		nets = append(nets, n)
	}
	return nets, nil
}

func invalidTrustedProxy(field, reason string) error {
	return common.NewError("invalid trusted proxy <", field, ">: ", reason)
}

func parseTrustedProxy(field string) (*net.IPNet, error) {
	if !strings.Contains(field, "/") {
		ip := net.ParseIP(field)
		if ip == nil {
			return nil, invalidTrustedProxy(field, "not an IP address or CIDR range")
		}
		if ip4 := ip.To4(); ip4 != nil {
			ip = ip4
		}
		bits := len(ip) * 8
		return &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)}, nil
	}

	_, network, err := net.ParseCIDR(field)
	if err != nil {
		return nil, invalidTrustedProxy(field, "not an IP address or CIDR range")
	}
	// IPNet.String normalizes IPv4-mapped networks to IPv4. Check the
	// effective prefix before saving so a mapped /96 cannot become IPv4 /0.
	ones, bits := network.Mask.Size()
	if bits == 128 && network.IP.To4() != nil {
		ones -= 96
	}
	if ones == 0 {
		return nil, invalidTrustedProxy(field, "it would trust every address")
	}
	return network, nil
}

// normalizeTrustedProxies is the value Save stores: each entry in its
// canonical form, one comma between them.
func normalizeTrustedProxies(value string) (string, error) {
	nets, err := ParseTrustedProxies(value)
	if err != nil {
		return "", err
	}
	entries := make([]string, len(nets))
	for i, n := range nets {
		entries[i] = n.String()
	}
	return strings.Join(entries, ","), nil
}

// GetTrustedProxies returns the peers whose X-Forwarded-* headers the panel
// believes.
func (s *SettingService) GetTrustedProxies() ([]*net.IPNet, error) {
	value, err := s.getString("trustedProxies")
	if err != nil {
		return nil, err
	}
	return ParseTrustedProxies(value)
}
