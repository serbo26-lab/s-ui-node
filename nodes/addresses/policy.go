// Package addresses contains node address selection without DNS or runtime I/O.
package addresses

import (
	"errors"
	"math/rand/v2"
	"net/netip"
	"strings"
)

const (
	Sequential               = "sequential"
	Random                   = "random"
	MaxMembers               = 128
	MinIntervalSeconds int64 = 60
	MaxIntervalSeconds int64 = 365 * 24 * 60 * 60
)

type Member struct {
	IP     string `json:"ip"`
	Rotate bool   `json:"rotate"`
}

func CanonicalIP(value string) (string, error) {
	ip, err := netip.ParseAddr(strings.TrimSpace(value))
	if err != nil || !ip.Is4() || !ip.IsGlobalUnicast() {
		return "", errors.New("node_address_invalid_ipv4")
	}
	return ip.String(), nil
}

func Normalize(members []Member) ([]Member, error) {
	if len(members) == 0 || len(members) > MaxMembers {
		return nil, errors.New("node_address_pool_size_invalid")
	}
	result := make([]Member, 0, len(members))
	seen := make(map[string]bool, len(members))
	for _, member := range members {
		ip, err := CanonicalIP(member.IP)
		if err != nil {
			return nil, err
		}
		if seen[ip] {
			return nil, errors.New("node_address_duplicate")
		}
		seen[ip] = true
		member.IP = ip
		result = append(result, member)
	}
	return result, nil
}

func ValidateSchedule(method string, interval int64) error {
	if method != Sequential && method != Random {
		return errors.New("node_address_method_invalid")
	}
	if interval < MinIntervalSeconds || interval > MaxIntervalSeconds || interval%60 != 0 {
		return errors.New("node_address_interval_invalid")
	}
	return nil
}

// Select skips excluded and current addresses. A sole different eligible address
// is selected once; zero alternatives produces no DNS write or failed operation.
func Select(members []Member, current, method string, pick func(int) int) (string, bool) {
	if method == Random {
		return selectRandom(members, current, pick)
	}
	start := -1
	for index, member := range members {
		if member.IP == current {
			start = index
			break
		}
	}
	for offset := 1; offset <= len(members); offset++ {
		member := members[(start+offset)%len(members)]
		if member.Rotate && member.IP != current {
			return member.IP, true
		}
	}
	return "", false
}

func selectRandom(members []Member, current string, pick func(int) int) (string, bool) {
	candidates := make([]string, 0, len(members))
	for _, member := range members {
		if member.Rotate && member.IP != current {
			candidates = append(candidates, member.IP)
		}
	}
	if len(candidates) == 0 {
		return "", false
	}
	if pick == nil {
		pick = rand.IntN
	}
	return candidates[pick(len(candidates))], true
}
