# Node website

[English](nodes-website.md) | [Русский](nodes-website.ru.md)

<!-- navigation -->
[Overview](../README.md) · [All guides](index.md)
<!-- /navigation -->

<!-- contents -->
**Contents**

1. [Which listeners share a port](#which-listeners-share-a-port)
1. [How requests reach the website](#how-requests-reach-the-website)
1. [Check nginx after a change](#check-nginx-after-a-change)
1. [Disable the website](#disable-the-website)
<!-- /contents -->

Enable **Website** in **Nodes → Server** after configuring the node domain and certificate.
The agent must support the website capability; update it explicitly before enabling this
option. The panel installs the nginx package through the node's restricted host helper.

The website serves a static Coming soon page. It uses the node domain for supported
connection addresses and SNI. Inbound identifiers, client credentials and assignments are
retained. The option is disabled by default.

## Which listeners share a port

Compatible automatic TCP listeners share one public port, starting at 443. Native ShadowTLS
v3 and REALITY authentication stages precede native Trojan authentication when present;
unauthenticated HTTP requests reach nginx and its web-transport routes. Without either
native protocol, nginx owns the public TLS listener. WebSocket, HTTPUpgrade, HTTP/2 and gRPC
use distinct stable paths or service names in this projection; subscriptions contain those
effective values. The saved template paths are restored when Website is disabled.

Hysteria2 has a separate UDP reservation, also starting at 443. An occupied UDP port does
not move a free TCP listener. Explicit ports are retained; an explicit conflict is rejected.
Multiple REALITY stages can share a socket only when their normalized private-key/Short-ID
authentication sets do not overlap. Overlapping native listeners and incompatible TLS
policies retain their separate sockets. The Website dialog reports the confirmed endpoint
and whether it is shared, separate or unsupported.

| Inbound | Website integration |
| --- | --- |
| VLESS with REALITY, including TCP-based web transports | Private nginx HTTPS handshake target; sing-box retains the public listener |
| Trojan with regular TLS, without an additional transport | Native HTTP fallback to nginx |
| ShadowTLS v2/v3 | Native website handshake; v3 can join the shared TCP chain |
| Hysteria2 without packet obfuscation | Native HTTP/3 masquerade proxy to nginx |
| VLESS, VMess or Trojan with TLS and WebSocket/HTTPUpgrade | nginx TLS termination and a private transport backend |
| VLESS, VMess or Trojan with TLS and HTTP/2/gRPC transport | nginx HTTP/2 frontend and a private HTTP/2 backend |

## How requests reach the website

On separate sockets, HTTP transports retain their configured path or gRPC service name. With
an empty or root path, nginx distinguishes transport requests from ordinary browser
requests: upgrades reach WebSocket/HTTPUpgrade, the configured method reaches HTTP/2 (PUT by
default), POST reaches gRPC, and ordinary GET requests serve the website. HTTP transports
configured to use GET or HEAD on the root path retain their native listener because their
requests cannot be distinguished from browser requests. REALITY web transports retain native
TLS authentication and can participate in the shared chain; unauthenticated TLS handshakes
continue to the website. ShadowTLS v1 remains unchanged because it cannot provide this HTTP
fallback. Packet obfuscation prevents an ordinary HTTP/3 browser from reaching Hysteria2's
masquerade, so an obfuscated inbound does not acquire a website. Other raw protocols retain
their existing configuration.

The nginx HTTP transport frontend supports TLS 1.2 and 1.3. Inbounds with ECH,
client-certificate authentication or custom cipher/curve policies retain their native TLS
listener instead of silently losing those policies.

The shared native chain carries physical source addresses through strict private PROXYv2
hops. Only planned loopback listeners consume these headers; public listeners do not trust
them. nginx replaces forwarded address headers and HTTP transport backends listen only on
loopback. Authenticated downstream connections own the traffic counters, avoiding duplicate
accounting of internal fallback hops.

## Check nginx after a change

nginx runs as a child of the unprivileged node agent with its own configuration, certificate
files, prefix and temporary directories. It does not replace system nginx configuration or
reload another nginx service. Access logging is disabled; error logging uses the node
service's bounded journal. Port 80 remains available to the existing HTTP-01 certificate
workflow.

On each start, reload or rollback the agent sends a fresh challenge over loopback.
Only a worker that loaded this configuration can confirm it. The agent then checks
the page and the expected TLS certificate. The challenge stays out of website
responses and subscriptions. If reload fails, the agent rejects the change and
tries to restore the previous configuration with the latest access permissions.
A browser may still see the previous page while recovery is in progress. Check
the applied revision and the agent's running status before relying on the change.

On Linux the agent requests SIGTERM for its foreground nginx master if the
agent dies unexpectedly. The master then stops its workers. Use the installed
systemd unit or an equivalent supervisor that stops the entire control group
before restarting the agent. This also handles a hung master. A standalone
command alone does not provide automatic restart or group cleanup.

## Disable the website

Website configuration follows the node's durable configuration and certificate resources.
Disabling it stops the managed nginx process and restores the original inbound ports, paths
and handshake settings. Its watchdog stays disabled until Website is enabled again.
Hysteria2 serves the page over HTTP/3 on its UDP port. These responses provide
protocol-specific website fallback, not a guarantee of indistinguishability under every form
of network analysis.
