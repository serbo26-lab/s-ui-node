# Node website

Enable **Website** in **Nodes → Server** after configuring the node domain and certificate. The agent must support the website capability; update it explicitly before enabling this option. The panel installs the nginx package through the node's restricted host helper.

The website serves a static Coming soon page. It uses the node domain for supported connection addresses and SNI. Inbound identifiers, public ports, client credentials and assignments are retained. The option is disabled by default.

| Inbound | Website integration |
| --- | --- |
| VLESS with REALITY, including TCP-based web transports | Private nginx HTTPS handshake target; sing-box retains the public listener |
| Trojan with regular TLS, without an additional transport | Native HTTP fallback to nginx |
| ShadowTLS | Private nginx HTTPS handshake target |
| Hysteria2 without packet obfuscation | Native HTTP/3 masquerade proxy to nginx |
| VLESS, VMess or Trojan with TLS and WebSocket/HTTPUpgrade | nginx TLS termination and a private transport backend |
| VLESS, VMess or Trojan with TLS and HTTP/2/gRPC transport | nginx HTTP/2 frontend and a private HTTP/2 backend |

HTTP-based transports retain their configured path or gRPC service name. With an empty or root path, nginx distinguishes transport requests from ordinary browser requests: upgrades reach WebSocket/HTTPUpgrade, the configured method reaches HTTP/2 (PUT by default), POST reaches gRPC, and ordinary GET requests serve the website. HTTP transports configured to use GET or HEAD on the root path retain their native listener because their requests cannot be distinguished from browser requests. REALITY retains its native transport listener and forwards unauthenticated TLS handshakes to the private website. Packet obfuscation prevents an ordinary HTTP/3 browser from reaching Hysteria2's masquerade, so an obfuscated inbound does not acquire a website. Other raw protocols retain their existing configuration.

The nginx HTTP transport frontend supports TLS 1.2 and 1.3. Inbounds with ECH, client-certificate authentication or custom cipher/curve policies retain their native TLS listener instead of silently losing those policies.

For native fallback, sing-box keeps the public listener and its original source address. For HTTP transports, nginx replaces forwarded address headers and the backend listens only on loopback. A generic stream proxy is not inserted before every protocol.

nginx runs as a child of the unprivileged node agent with its own configuration, certificate files, prefix and temporary directories. It does not replace system nginx configuration or reload another nginx service. Access logging is disabled; error logging uses the node service's bounded journal. Port 80 remains available to the existing HTTP-01 certificate workflow.

Website configuration follows the node's durable configuration and certificate resources. Disabling it stops the managed nginx process and restores the original inbound configuration. A public HTTPS page is served on compatible TCP inbound ports; Hysteria2 serves the page over HTTP/3 on its UDP port.
