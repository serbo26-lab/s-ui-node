# Shadowrocket subscriptions

[English](shadowrocket.md) | [Русский](shadowrocket.ru.md)

<!-- navigation -->
[Overview](../README.md) · [All guides](index.md)
<!-- /navigation -->

The panel offers two independently refreshed objects and one installation page. Publishing is off by default. The YAML dialect and application actions are experimental. A successful HTTP response confirms delivery only. Verify import, repeat refresh, parameter retention and connections separately on the intended device.

## Enable publishing

In **Settings → Shadowrocket Subscription**, enable publishing and save a shared UTF-8 rules template. The editor supports text, file import/export, ordering, validation and a masked preview. Apply the draft, then save Settings. Unknown lines, comments, line endings and a UTF-8 BOM are preserved. The maximum source size is 512 KiB. An empty template leaves the configuration unavailable while server subscriptions can still work.

* For a reverse proxy, set the complete public subscription URL (`subURI`), including the external port and base path. Preserve the format query and both nested paths. Verify the proxy's external certificate separately.
* For direct service, use the subscription domain, port, path and TLS files. Without a domain, set an explicit public IPv4 or IPv6 address. IPv6 literals are bracketed in URLs. A direct HTTPS certificate must cover the chosen host or IP. This check covers the name only. Check validity and trust separately.
* Use HTTPS for delivery. HTTP exposes credentials. The panel never guesses the address from the admin URL, request headers, listener address or a node.

Open the saved client's **Shadowrocket** tab in the client or QR dialog. Copy the personal page URL or the two component URLs. Treat links, QR codes and backups as credentials. Disable logging of subscription paths, query strings and bodies in reverse proxies and monitoring tools. Avoid link preview services.

## HTTP contract

Paths are relative to the subscription base. GET downloads content. HEAD checks availability without downloading external subscriptions. All three routes require an active, unexpired client with remaining quota and enabled publishing. Replies use `private, no-store`. Unavailable resources return the standard generic subscription error.

| Path | Result |
| --- | --- |
| `{client}?format=shadowrocket` | UTF-8 YAML containing only `proxies`. The normal profile title, update interval and usage headers are supplied. App display is unverified. |
| `{rule-token}/shadowrocket.conf` | UTF-8 text with a signed, client-specific rules URL. The token binds the client ID, creation time and current name to the panel secret. It grants no access to the server list. |
| `{client}/shadowrocket/install` | Localized installation page with two actions, manual copying and locally generated QR images. |

The client name is one encoded path segment. A rename requires new links. Changing the panel secret invalidates the signed rules URL. Editing rules and changing assignments keep the URLs stable. Removing access stops further downloads. Previously downloaded files remain on the device. Existing URLs and User-Agent selection, including Shadowrocket, retain their prior behavior.

## Server selection and limits

The list uses enabled assigned local inbounds, confirmed node access including group grants, assigned external connections and published WARP registrations. Repeated names get numeric suffixes. Saved external subscriptions are queried on a server-list GET only. Preview shows saved entries and skips remote downloads. A malformed entry can be omitted. Review the reasons next to the client links.

If an assigned source supplies no usable entries, including HTML or malformed JSON with HTTP 200, other healthy assignments remain available. When nothing can be served in this case, GET returns the generic HTTP 400 error. Removing all assignments deliberately returns HTTP 200 with `proxies: []`. Previous data is never substituted.

External VMess links accept `aid` and `port` as decimal integers or digit strings. The `aid` range is 0 through 65535 and an omitted field defaults to 0. Ports range from 1 through 65535. Invalid values exclude the entry. Both fields are numeric in YAML.

| Source | Projection and limits |
| --- | --- |
| VLESS, VMess, Trojan | Applicable credentials, SNI, ALPN, fingerprint, TLS, REALITY public settings, VLESS flow and packet encoding. TCP, WebSocket, HTTP upgrade, HTTP and gRPC are candidates. Ambiguous TLS, certificate pinning, ECH, multiplexing and unsupported transports are rejected in the guarded conversions. |
| Hysteria, Hysteria2, TUIC, AnyTLS | TLS and protocol fields where available. Hysteria2 includes port ranges, hop interval and supported Salamander or Gecko options. Device support is unknown. |
| HTTP, SOCKS5, Shadowsocks, Snell | Only mapped options. Unsupported plugins, transports and chained external entries are skipped. |
| WireGuard | An assigned external `wireguard` URI with the client's key, public peer key and host address prefixes (/32 or /128). Supports a single endpoint, optional pre-shared key, allowed IPs, reserved bytes, DNS, MTU, UDP, remote resolution and keepalive. Unknown WG extensions cause rejection. Server endpoints are never used as a source of keys. |
| WARP-AWG | Existing client registrations under the active single-slot or IP-limit policy. Includes applicable IPs, peer, port, allowed ranges, reserved bytes, DNS, UDP, MTU and optional keepalive. The existing `amnezia-wg-option` map carries active junk parameters, `i1`, timing ranges, `version: 3` and enabled trailer/cookie options. These fields do not establish AWG 3.1 support in the app. No provider registration is initiated. |

The list has no rules, DNS section, anchors or aliases. A proxy may have its own DNS fields. Clash templates and chains are independent. Standalone assignments are published as such. A configured Clash chain does not create a Shadowrocket chain. Do not rely on this output for a mandatory intermediate hop.

## Install, refresh and troubleshoot

1. On the personal page choose **Add subscription**. Check the imported servers in Shadowrocket. If necessary copy the URL into a new server subscription.
2. Return, confirm the list and choose **Add configuration**. Alternatively add the rules URL as a remote configuration. Check the active file and global routing before selecting the new file. The page never starts the VPN or assumes activation.
3. Refresh each object separately. Change an assignment and check only the server list. Move a rule and refresh the remote file. Verify the selected server, first matching rule, fallback and global routing after each step.

The optional `update-url` in `[General]` is replaced during delivery with the recipient's rules address. Empty or duplicate directives are rejected. An absent directive stays absent. Other URLs are preserved. The panel does not fetch template URLs or run embedded code. The recipient may process them. Never put personal credentials or secrets into the shared template. Use built-in `PROXY` as a candidate for the selected server and check its actual behavior before deployment. Named servers may be missing for some clients.

For missing entries check diagnostics, grants, applied node state, active WARP slots and external sources. For failed refresh check the public path, client entitlement, certificate, DNS and reachability with the current proxy. No global bypass is added. Native backups retain settings. The original-S-UI-compatible export omits the extension.

See [other subscription formats](subscriptions.md).
