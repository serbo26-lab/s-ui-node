package nodeagent

import (
	"net/netip"

	ipruntime "github.com/alireza0/s-ui/antiabuse/runtime"
	"github.com/alireza0/s-ui/nodewebsite"
)

type websiteGuard struct {
	*ipruntime.Runtime
	sources *nodewebsite.Sources
}

func (g websiteGuard) ForwardedSourceAt(peer netip.Addr, local netip.AddrPort, headers []string) netip.Addr {
	if address, managed := g.sources.Forwarded(peer, local, headers); managed {
		return address
	}
	return g.ForwardedSource(peer, headers)
}
