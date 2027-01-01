# Node IP addresses

[English](node-addresses.md) | [Русский](node-addresses.ru.md)

<!-- navigation -->
[Overview](../README.md) · [All guides](index.md)
<!-- /navigation -->

<!-- contents -->
**Contents**

1. [Before adding addresses](#before-adding-addresses)
1. [Switch the published address](#switch-the-published-address)
1. [Check DNS and pending changes](#check-dns-and-pending-changes)
<!-- /contents -->

In **Nodes → Server → IP addresses**, save the IPv4 addresses already configured on the
server. Refresh discovers interface addresses through the node agent; routed or externally
translated addresses can be entered manually. Discovery does not add or remove
operating-system addresses. Update the agent explicitly if the panel reports that its
address-pool capability is unavailable.

## Before adding addresses

The node needs a managed Cloudflare domain with one DNS-only A record. SSH keeps its
original address. The subscription keeps the same domain and credentials. Inbound listeners
must accept the pool addresses; a listener explicitly bound to one member cannot serve the
other members. The panel does not rewrite listener bindings or network routes automatically.

Update existing Linux agents before rotating addresses on a Hysteria2 Gecko or
Salamander listener or a Hysteria XPlus listener. The agent uses the packet's
local destination as the source of the reply on a wildcard socket. To verify a
pool, connect to each IP with the original TLS server name from a client that
checks the UDP peer. An HTTPS check alone only tests TCP. If an upstream NAT
maps multiple public IPs to one local address, the gateway must preserve the
return path.

## Switch the published address

Save the list, then use an address's switch action to publish it. The published address is
shown separately from a pending change. The automatic-rotation checkbox on each row controls
eligibility; it does not prevent manual selection or block connections to that address.
Order can be changed with the arrow actions.

Automatic rotation is off by default. Choose sequential or random selection and an interval
in whole minutes, from 1 to 525600. Sequential selection cycles through eligible addresses;
random selection excludes the currently published address. If no alternative is eligible, no
DNS write is made. A successful manual switch starts the next interval again. Turning
rotation off keeps the published address.

## Check DNS and pending changes

DNS changes do not restart sing-box or disconnect existing sessions. New sessions use the
address returned by the client's resolver; cached DNS and reused tunnels can continue using
the old address. Rotation changes the incoming endpoint, not the node's outgoing source
address. Excluded addresses remain configured on the server. This feature does not test
regional reachability or detect blocking.

Pending operations and schedules are included in standard database and archive backups.
After restart or restore, the resource worker reads the owned DNS record before making
another change. A newer owned address within the saved pool is adopted. An unknown address,
foreign record or additional A/AAAA/CNAME record pauses rotation for review. The panel does
not overwrite that DNS state blindly. While the panel is unavailable, the agent continues
serving its saved configuration and no new DNS rotations occur. Missed intervals are not
replayed in a burst.
