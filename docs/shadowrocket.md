# Shadowrocket subscriptions

[English](shadowrocket.md) | [Русский](shadowrocket.ru.md)

<!-- navigation -->
[Overview](../README.md) · [All guides](index.md)
<!-- /navigation -->

<!-- contents -->
**Contents**

1. [Enable publishing](#topic-1)
1. [HTTP contract](#topic-2)
1. [Server selection and limits](#topic-3)
1. [Route a VLESS connection through WARP-AWG](#topic-4)
1. [Install, refresh and troubleshoot](#topic-5)
1. [Device compatibility and verification](#topic-6)
<!-- /contents -->

The panel offers two independently refreshed objects and one installation page. Publishing is
off by default. The YAML dialect and application actions are experimental. A successful HTTP
response confirms delivery only. Verify import, repeat refresh, parameter retention and
connections separately on the intended device.

<a id="enable-publishing"></a>

<a id="topic-1"></a>

## Enable publishing

In **Settings → Shadowrocket Subscription**, enable publishing and save a shared UTF-8 rules
template. The editor supports text, file import/export, ordering, validation and a masked
preview. Apply the draft, then save Settings. Unknown lines, comments, line endings and a UTF-8
BOM are preserved. The maximum source size is 512 KiB. An empty template leaves the
configuration unavailable while server subscriptions can still work.

- For a reverse proxy, set the complete public subscription URL (`subURI`), including the
  external port and base path. Preserve the format query and both nested paths. Verify the
  proxy's external certificate separately.
- For direct service, use the subscription domain, port, path and TLS files. Without a domain,
  set an explicit public IPv4 or IPv6 address. IPv6 literals are bracketed in URLs. A direct
  HTTPS certificate must cover the chosen host or IP. This check covers the name only. Check
  validity and trust separately.
- Use HTTPS for delivery. HTTP exposes credentials. The panel never guesses the address from the
  admin URL, request headers, listener address or a node.

The panel trims surrounding whitespace including U+0085 from pasted IP addresses. U+FEFF remains
invalid. Avoid a colon with no port in explicit URLs such as `https://proxy.invalid:/`. The
preview uses a placeholder and Shadowrocket publication remains unavailable until the URL is
corrected.

Open the saved client's **Shadowrocket** tab in the client or QR dialog. Copy the personal page
URL or the two component URLs. Treat links, QR codes and backups as credentials. Disable logging
of subscription paths, query strings and bodies in reverse proxies and monitoring tools. Avoid
link preview services.

### Publishing settings

| Setting | Default | Purpose |
| --- | --- | --- |
| `subShadowrocket` | `false` | Enables Shadowrocket delivery. |
| `subShadowrocketConf` | Empty string | Shared UTF-8 rules template. |
| `subShadowrocketIP` | Empty string | Public IP for direct delivery without a domain. |
| `subShadowrocketChains` | `[]` | Independent WARP-AWG relay assignments. |
| `subShadowrocketWarpOnlyChains` | `[]` | Node relay assignments limited to WARP-only groups. |
| `subShadowrocketFilter` | `{"version":1,"enabled":false,"allow":[]}` | Exact Shadowrocket publication permits. |
| `subImportEnabled`, `subImportApps` | Shared quick-import catalog | Installation availability, not subscription revocation. |

At most one nonempty `update-url` directive is accepted in `[General]`. Delivery replaces only
its value, preserving comments, BOM and line endings. Duplicate or empty directives are
rejected. Remove the line to omit `update-url`.

<a id="http-contract"></a>

<a id="topic-2"></a>

## HTTP contract

Paths are relative to the subscription base. GET downloads content. HEAD checks availability
without downloading external subscriptions. All routes require an active, unexpired client with
remaining quota and enabled publishing. Replies use `private, no-store`. Unavailable resources
return the standard generic subscription error.

| Path | Result |
| --- | --- |
| `{client}?format=shadowrocket` | UTF-8 YAML containing only `proxies`. Title headers are described below. The update interval and traffic counters are preserved. App display is unverified. |
| `{rule-token}/shadowrocket.conf` | UTF-8 text with a signed, client-specific rules URL. The token binds the client ID, creation time and current name to the panel secret. It grants no access to the server list. |
| `{client}/shadowrocket/install` | Localized installation page with two actions, manual copying and locally generated QR images. |
| `{client}?format=import-shadowrocket` | Same page. Both installation URLs require [Quick subscription import](subscriptions.md#shadowrocket-import) to be enabled globally and for Shadowrocket. The switches have no effect on server or rules refresh. |

The client name is one encoded path segment. A rename requires new links. Changing the panel
secret invalidates the signed rules URL. Editing rules and changing assignments keep the URLs
stable. Removing access stops further downloads. Previously downloaded files remain on the
device. Existing URLs and User-Agent selection, including Shadowrocket, retain their prior
behavior.

<a id="admin-link-preview"></a>

### Administrator link preview

`GET api/shadowrocket/links?id=1` uses an authenticated panel browser session. The path is
relative to the administration root, not the subscription listener. The response can contain
`obj.servers`, `obj.rules`, `obj.install`, `obj.count`, and `obj.issues` or `obj.problem` when
applicable. The rules URL requires a nonempty template, the installation URL requires enabled
quick import. `count` covers locally available records without downloading external sources.

The token-authenticated `GET apiv2/shadowrocket/links?id=1` returns the same preview. Obtain
the signed rules URL from the panel; do not construct it from the client name. Do not retain links
in public logs. See the [APIV2 guide](api.md).

### List title

Only successful GET and HEAD requests with `?format=shadowrocket` receive matching
`Profile-Title` and `Subscription-Title` values. Each starts with `base64:` followed by standard
padded Base64 of the UTF-8 title. The panel uses the same source as ordinary subscriptions,
taking the client remark or falling back to the client name when absent, then removing control
characters.

`Content-Disposition` uses `inline` with a safe ASCII `filename` and an RFC 5987 UTF-8
`filename*`. The sanitized stem gets one `.yaml` extension. For `Контроль` these names are
`subscription.yaml` and `Контроль.yaml` respectively. Each server retains its own `name`. The
body is plain UTF-8 YAML. Check which title the app uses on import and refresh separately.
Omitting `format` can also return HTTP 200 in a legacy format. Inspect the root key and server
list.


For a WARP-only node group, the direct node is omitted from Shadowrocket, just as from
other direct subscription formats. This does not automatically add a Shadowrocket chain.
Other eligible connections remain available; without any, the valid list can be empty.
The latest successful delivery timestamp records only the server YAML GET.

<a id="server-selection"></a>

<a id="topic-3"></a>

## Server selection and limits

The list uses enabled assigned local inbounds, confirmed node access including group grants,
assigned external connections and published WARP registrations. Repeated names get numeric
suffixes. Saved external subscriptions are queried on a server-list GET only. Preview shows
saved entries and skips remote downloads. A malformed entry can be omitted. Review the reasons
next to the client links.

Each remote subscription contributes up to 2,000 usable servers. The limit does not affect the
next source. External JSON outbounds and decoded VMess links allow 16 levels of nesting,
counting the root object. This limit does not apply to local or node `OutJson` metadata. The
YAML omits `metadata`. A single ALPN string becomes a one-item list. Lists keep their order and
must contain only strings. The panel reads local and confirmed node assignments after remote
downloads.

If conversion of active assignments encounters errors and leaves no usable entries, GET returns
the generic HTTP 400 error. This covers direct links, local inbounds, confirmed nodes and
subscription sources, including HTML returned with HTTP 200. Partial success preserves valid
entries in publication order. With no conversion error, removing all active assignments or
waiting for a registration produces HTTP 200 with `proxies: []` when nothing is ready. Revoking
the client's own access stops delivery. No previous data is substituted. Preview reports reasons
for locally available records. The `deferred` notice means the remote list is checked only on
GET.

### Publication limits

Expand the limits below the Shadowrocket chain editor. Select a client and add verified
variants. The table applies to all clients after assignment, group and mandatory binding
checks. Other applications keep their own exports. Upgrades without a policy start with
the filter off. Enabling an empty table denies publication, including at existing URLs.

Each permit must match in full. The panel checks the node and exact inbound, local inbound,
external source or WARP profile, protocol, transport, TLS, role and endpoint. A signature pins
the effective options including SNI, WS path, certificate checks and UDP. A display name
cannot grant access. Managed credentials and current registration keys can rotate within
the assigned object. Reapprove the table if the panel secret changes. The table omits
source URLs. A permit applies to the same exact URI for every client already assigned that
source. Reordering links is safe. Changing a source URI requires new approval.

Approve both the EXIT and its matching HOP. A used HOP remains visible. An independent
WARP entry alone cannot authorize its use as a relay. Losing a permitted HOP removes the
dependent EXIT. Disabling the filter preserves WARP-only restrictions.

Ordinary preview, HEAD, rules and installation never contact a provider. Explicit inspection
reads one assigned source. A list GET fetches only approved sources at the exact URL without
following redirects and checks each returned entry again. Deferred sources have an unknown
final count. With limits enabled, an empty final GET returns HTTP 400. HEAD, installation
and rules can proceed with an approved deferred source if there are no named dependencies.

With limits enabled use simple rules with available targets, built-in policies, static
`select` groups and recognized `[General]` options. Missing targets, cycles, remote rule sets,
inline `[Proxy]` entries or unsupported directives block publication with `rules:filter.target`.
Named targets must resolve without a provider request. Apply the rule and chain edits in the
constructor to preview them together before saving. With an active filter, Settings blocks
unsupported directives and shows the first affected line. The client card distinguishes an
empty filtered list (`emptyFilter`) from unavailable rule targets (`filterRules`) and revoked
client access (`access`). A general settings reset preserves limits. If the signing key changes,
review and approve the connections again (`reapprove`). The `experimentalAWG` notice flags
AWG 3 options or server IP refresh for device testing. It does not change the YAML.

Disable Shadowrocket
publishing before a downgrade. Devices may retain old entries. Enforce routing separately
on the servers.

### Revoking access

In tests on Shadowrocket 2.2.93 (3488) for macOS, both HTTP 400 and HTTP 200 with `proxies: []`
left the previous list in place across an app restart. The next nonempty update succeeded.
Changing the feed alone does not invalidate saved credentials.

Confirm enforcement on each inbound. The local core updates users and closes tracked sessions.
An agent needs the new access revision and can enforce a previously delivered expiry while
offline. Check group membership for remaining grants. Revoke third-party access at its source.
Removing a WARP profile assignment, disabling a client or exhausting a quota does not by itself
invalidate a provider key. Wait for [WARP revocation](warp.md) to finish before deleting a
client. Deletion also removes the client's local queue.

### Conversion fidelity

For local and confirmed node inbounds, routing fields are checked in the original `OutJson` and
again after applying client settings. The JSON column below applies to both checks.

Set the VMess method in JSON `security`. YAML uses `cipher` for the result. Supported methods
are `auto`, `none`, `aes-128-gcm` and `chacha20-poly1305`. Omission and the empty string default
to `auto`. Other values, including `zero` and `aes-128-ctr`, give `unsupported.security`. The
selectors `scy` and `cipher` belong to other formats. Either key in JSON excludes the record
with `unsupported.scy` or `unsupported.cipher`, even alongside `security`. Base64 VMess links
allow automatic selection only.

SOCKS accepts an omitted version, the empty string, the string `"5"` or a number exactly equal
to 5. Both `5.0` and `5e0` qualify. Values such as `5.0000000000000001`, 4 and 4a exclude the
record with `unsupported.version`. The comparison uses the original numeric token available to
the Shadowrocket converter. These rules apply only to Shadowrocket subscriptions.

External JSON `outbounds` and Base64 VMess links are checked before conversion. A required
intermediate hop excludes the dependent entry, even when the referenced server is present.
Independently assigned servers retain their order. The converter never follows references or
creates a direct substitute. Only top-level field names are matched, ignoring case and treating
`_` as `-`. Duplicate spellings of a routing field give `invalid`.

| Field | External JSON outbound | Decoded VMess link |
| --- | --- | --- |
| `chain`, `underlying-proxy`, `proxy-pass` | Omit the field or use the exact empty string `""` for direct use. | Same as JSON. |
| `dialer-proxy`, `detour` | Omission, `null` and `""` keep the existing direct behavior. | Omission and `null` are allowed. Even `""` is rejected. |

Other values, including whitespace-only strings, numbers, booleans, arrays and objects, exclude
that entry. A rejected dependency uses a fixed code such as `unsupported.underlying-proxy`.
Ordinary URI query parameters retain their stricter validation. For example, `?chain=` still
gives `unsupported.query`. A refresh checks the current source again. A previously valid exit is
never reused when its new version requires a hop.

External VMess links accept `aid` and `port` as decimal integers or digit strings. The `aid`
range is 0 through 65535 and an omitted field defaults to 0. Ports range from 1 through 65535.
Invalid values exclude the entry. Both fields are numeric in YAML.

| Source | Projection and limits |
| --- | --- |
| VLESS, VMess, Trojan | Applicable credentials, SNI, ALPN, fingerprint, TLS, REALITY public settings, VLESS flow and packet encoding. TCP, WebSocket, HTTP upgrade, HTTP and gRPC are candidates. Ambiguous TLS, certificate pinning, ECH, multiplexing and unsupported transports are rejected in the guarded conversions. |
| Hysteria, Hysteria2, TUIC, AnyTLS | TLS and protocol fields where available. Hysteria2 includes port ranges, hop interval and supported Salamander or Gecko options. Device support is unknown. |
| HTTP, SOCKS5, Shadowsocks, Snell | Only mapped options. Unsupported plugins, transports and chained external entries are skipped. |
| WireGuard | An assigned external `wireguard` URI with the client's key, public peer key and host address prefixes (/32 or /128). Supports a single endpoint, optional pre-shared key, allowed IPs, reserved bytes, DNS, MTU, UDP, remote resolution and keepalive. Unknown WG extensions cause rejection. Server endpoints are never used as a source of keys. |
| WARP-AWG | Existing client registrations under the active single-slot or IP-limit policy. Includes applicable IPs, peer, port, allowed ranges, reserved bytes, DNS, UDP, MTU and optional keepalive. The existing `amnezia-wg-option` map carries active junk parameters, `i1`, timing ranges, `version: 3` and enabled trailer/cookie options. These fields do not establish AWG 3.1 support in the app. No provider registration is initiated. |

The list has no rules, DNS section, anchors or aliases. A proxy may have its own DNS fields.
Clash templates and chains are independent.

### Conversion examples

| Synthetic input | Result in this version |
| --- | --- |
| VLESS with `type=ws&path=%2Fdemo&host=edge.invalid` | Preserves `network: ws`, path `/demo` and the Host header. |
| Same link with `type=xhttp` | Skipped with `transport`. No WebSocket substitution. |
| `hysteria2://example@hy.invalid:443` | Standalone Hysteria2 entry. Adding `?keepalive=300` yields `unsupported.keepalive`. URI support does not establish a YAML field mapping. |
| `dialer-proxy=hop` or `detour=hop` | Skipped with `unsupported.dialer-proxy` or `unsupported.detour`, including when the intermediate hop is missing. |

A mandatory WebSocket chain over XHTTP needs a separate dependency model, missing-hop handling
and device testing. Evidence for one pair of servers cannot establish WARP-AWG or general chain
support.

<a id="warp-awg-relay"></a>

<a id="topic-4"></a>

## Route a VLESS connection through WARP-AWG

1. Under **Settings → Shadowrocket Subscription**, choose a WARP-AWG profile with UDP enabled.
   Select local inbounds or managed nodes. **Select all** selects the currently available items.
   Save the settings and refresh the server list in Shadowrocket. The rules URL stays the same.
2. Check the direction **Shadowrocket → WARP-AWG → VLESS**. Choose the VLESS entry marked
   `[EXIT …]`. The YAML field `dialer-proxy` points to the exact published name of the client's
   WARP-AWG registration. One profile can serve multiple destinations. Each eligible
   registration produces its own VLESS entry. A destination can belong to one Shadowrocket
   profile at a time.
3. Check both endpoints before relying on the route. An on-screen label alone cannot establish
   the path. On Shadowrocket 2.2.93 for macOS a manually constructed subscription with a
   dangling reference could connect to the exit directly.

**Selection after an update.** Independent entries retain their order. The generator reserves
tunnel names, publishes dependent VLESS entries (EXIT) before their tunnels (HOP), then emits
each HOP once. The YAML field `dialer-proxy` must exactly match the published HOP name. After
import, each refresh and each restart, verify the full name, type, address, port and HOP of the
selected EXIT. If selection changed, choose the intended EXIT manually before connecting. Users
can still select the HOP alone.

**Upgrading an existing subscription.** All generated experimental EXIT names change on the
first refresh. A previous name could also refer to an independent entry. The server cannot tell
which list the app has cached. The suffix now uses the source, inbound, profile, registration
slot, effective address and port even for a single endpoint. Reordering other addresses,
renaming the HOP or rotating keys in the same slot leaves this suffix unchanged. Renaming a
target or editing its remark can change the full name. Independent entries using the reserved
endings `[EXIT …]`, `[server …]` or the legacy `via … #1`, including numbered variants, receive
a separate `[server …]` suffix. Ordinary independent labels are preserved.

See [device compatibility and verification](#device-compatibility). A successful YAML response
and the WIREGUARD indicator do not establish the actual route.

**Mandatory routes.** Only use this option for mandatory routing with independent server
enforcement. A controlled gateway must allow only the intended downstream service, block
unrelated traffic including DNS and alternate egress, and require the exit to accept only
authorized tunnel traffic. Verify both nodes and revoke obsolete admissions there. A
general-purpose WARP registration alone cannot enforce this restriction.

**Scope.** A general binding is mandatory for every client assigned the target.
Choose **WARP-only groups only** to preserve direct access for ordinary groups on the
same node. A conditional binding applies when the client's group is WARP-only on that node,
including when the same node is also assigned manually. A node may have just one Shadowrocket
binding. Save both changes together when moving a node between lists.

Without an explicit Shadowrocket binding, the restricted node is omitted even if a Clash
chain exists. Before sending the list, the server rechecks the affected node modes and
published registrations. It rejects a stale response if they changed. Switching the mode
preserves client credentials, quotas and accounting. Omitting direct entries does not revoke
previously downloaded credentials.

A node
selection covers the node as a whole. Only VLESS over plain WebSocket with TCP payloads is
eligible. TLS, mandatory UDP, flow, packet encoding, additional encryption and nested
dependencies are outside this mode. Ineligible entries on selected nodes are omitted. Existing
external inputs keep their original validation. There is no automatic conversion from a Clash
assignment.

**Missing registration.** A selected destination has no direct copy in the generated list. If
the client has no usable registration for its profile, the generator excludes that destination.
Other usable entries remain available. A failed conversion with no remaining usable entries
returns HTTP 400. The app can retain earlier data. Revoke access on the server when required.

**Maintenance.** Both chain settings start as `[]`. They store profile and
destination identifiers, so renaming preserves the association. Remove a binding explicitly
before deleting a referenced destination or profile. Removing a binding can make the destination
direct on the next refresh for ordinary groups. WARP-only nodes stay restricted. A general settings reset retains these bindings. Before rolling back
to a build that ignores the setting, stop publication for affected clients or withdraw their
assignments.

**Preserving required hops.** Keep an existing pair of IDs unchanged while a target is
unavailable. You can edit other bindings. New or changed pairs must pass all checks. Multiple
settings rows or an invalid list block binding edits. Check the original assignments and take a
backup before repairing such data.

The generator checks both the original inbound and the result of applying client options. An
override cannot lift an original protocol or transport restriction. Before sending YAML, the
server rechecks the affected bindings and the client's published tunnels. A concurrent change
can cause HTTP 400. Verify the assignments and refresh again. Previously cached data may still
be available on the device.

<a id="install-and-refresh"></a>

<a id="topic-5"></a>

## Install, refresh and troubleshoot

1. On the personal page choose **Add subscription**. Check the imported servers in Shadowrocket.
   If necessary copy the URL into a new server subscription.
2. If already subscribed, skip adding the subscription. Confirm the list and choose **Add
   configuration**. Alternatively add the rules URL as a remote configuration. Check the active
   file and global routing before selecting the new file. The page never starts the VPN or
   assumes activation.
3. After download, check the selected file in Config and Config mode under Global Routing.
   Verify file availability, file selection and actual rule behavior separately.
4. Refresh each object separately. Change an assignment and check only the server list. Move a
   rule and refresh the remote file. Verify the selected server, first matching rule, fallback
   and global routing after each step.

The optional `update-url` in `[General]` is replaced during delivery with the recipient's rules
address. Empty or duplicate directives are rejected. An absent directive stays absent. Other
URLs are preserved. The panel does not fetch template URLs or run embedded code. The recipient
may process them. Never put personal credentials or secrets into the shared template. Use
built-in `PROXY` as a candidate for the selected server and check its actual behavior before
deployment. Named servers may be missing for some clients.

For missing entries check diagnostics, grants, applied node state, active WARP slots and
external sources. For failed refresh check the public path, client entitlement, certificate, DNS
and reachability with the current proxy. No global bypass is added. Native backups retain
settings. The original-S-UI-compatible export omits the extension.

See [other subscription formats](subscriptions.md).

<a id="device-compatibility"></a>

<a id="topic-6"></a>

## Device compatibility and verification

These observations come from isolated tests of the previous experimental output on Shadowrocket
2.2.93 (3488) for macOS 12.7.6. They do not establish support for the new EXIT names, AmneziaWG
3.1 or the external route on the current client version.

| Scenario | Observation |
| --- | --- |
| EXIT before HOP | A request traversed both nodes in a local test. |
| HOP selected manually | Selection survived an unchanged refresh and restart. |
| HTTP 400 or `proxies: []` | Earlier entries remained cached across restart; the next nonempty update succeeded. |
| EXIT name disappears in the old output | The app could select an independent server and connect directly. |
| Reordered addresses or duplicate names in the old output | The connection's port changed despite the same displayed name. |

In two local tests of the previous generator, the final YAML was identical. After a restart the
operator manually selected the same independent entry without `dialer-proxy`. When the previous
list used that name for an EXIT, the request traversed AWG. When the preceding list contained
only an unrelated independent server, the request arrived directly. The cache mechanism is
unknown. New stable names reduce ambiguity but do not by themselves establish the route.

Before relying on the feature, repeat both transitions between lists, a change of assignments,
an app restart, HTTP 400 and an empty list on the target device. Check the selected EXIT's type,
address, port and linked HOP, and verify that traffic traverses both nodes. Enforce mandatory
routing on the servers independently of subscription contents.
