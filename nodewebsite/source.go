package nodewebsite

import (
	"net/netip"
	"sync/atomic"
)

// Sources trusts the single address written by our nginx only on its private
// loopback backends. It never grants forwarding trust to other listeners.
type Sources struct {
	ports atomic.Pointer[map[uint16]bool]
}

func (s *Sources) SetPlan(plan *Plan) {
	ports := map[uint16]bool{}
	if plan != nil {
		for _, site := range plan.Sites {
			ports[site.Backend] = true
		}
	}
	s.ports.Store(&ports)
}

func (s *Sources) Forwarded(peer netip.Addr, local netip.AddrPort, headers []string) (netip.Addr, bool) {
	ports := s.ports.Load()
	loopback := netip.MustParseAddr("127.0.0.1")
	if ports == nil || !(*ports)[local.Port()] || local.Addr().Unmap() != loopback || peer.Unmap() != loopback {
		return netip.Addr{}, false
	}
	if len(headers) != 1 {
		return netip.Addr{}, true
	}
	address, err := netip.ParseAddr(headers[0])
	if err != nil || address.Zone() != "" || address.IsUnspecified() || address.IsMulticast() {
		return netip.Addr{}, true
	}
	return address.Unmap(), true
}
