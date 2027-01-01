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

Shadowrocket reads servers from a personal YAML link and routing rules from a separate `.conf` link. A client can use the server list alone. Publishing starts disabled.

- [Set up the template and preview a client](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/shadowrocket.md).
- [Import the subscription on a device](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/import.md#shadowrocket).
- [Check the links through APIV2](api.md#shadowrocket-preview).

Support is experimental. Verify import, refresh and the actual route on the target app version. A successful response only confirms delivery.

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
| `subShadowrocketChains` | `[]` | WARP-AWG chains for all clients assigned to the selected inbounds or nodes. |
| `subShadowrocketWarpOnlyChains` | `[]` | Node relay assignments limited to WARP-only groups. |
| `subShadowrocketFilter` | `{"version":1,"enabled":false,"allow":[]}` | Connections allowed by the optional publication filter. |
| `subImportEnabled`, `subImportApps` | Shared quick-import catalog | Control the installation page. Existing subscription links remain valid. |

At most one nonempty `update-url` directive is accepted in `[General]`. Delivery replaces only
its value, preserving comments, BOM and line endings. Duplicate or empty directives are
rejected. Remove the line to omit `update-url`.

<a id="http-contract"></a>

<a id="topic-2"></a>

## HTTP contract

Paths are relative to the subscription base. GET downloads content. HEAD checks availability
without downloading external subscriptions. All routes require an active, unexpired client with
remaining quota and enabled publishing. Replies use `Cache-Control: private, no-store`. Unavailable resources
return the standard generic subscription error.

| Path | Result |
| --- | --- |
| `{client}?format=shadowrocket` | UTF-8 YAML containing only `proxies`. Title headers are described below. The update interval and traffic counters are preserved. App display is unverified. |
| `{rule-token}/shadowrocket.conf` | UTF-8 rules file. If the template includes `update-url`, it contains the client's signed rules URL. The token binds the client ID, creation time and current name to the panel secret. It grants no access to the server list. |
| `{client}/shadowrocket/install` | Localized page for importing the subscription and, if available, the rules. It includes copy buttons and locally generated QR codes. |
| `{client}?format=import-shadowrocket` | Same page. Both installation URLs require [Quick subscription import](subscriptions.md#shadowrocket-import) to be enabled globally and for Shadowrocket. The switches have no effect on server or rules refresh. |

The client name is one encoded path segment. A rename requires new links. Changing the panel
secret invalidates the signed rules URL. Editing rules and changing assignments keep the URLs
stable. Removing access stops further downloads. Previously downloaded files remain on the
device. Existing URLs and User-Agent selection, including Shadowrocket, retain their prior
behavior.

<a id="admin-link-preview"></a>

### Administrator link preview

Call `GET api/shadowrocket/links?id=1` with an administrator session or
`GET apiv2/shadowrocket/links?id=1` with a token. Both paths are relative to the panel URL.
Use the returned links as credentials. Never log them or derive the rules URL from a name.

The response includes `obj.servers` and, when available, `obj.rules` and `obj.install`.
`obj.count` counts local results, `obj.deferred` counts external subscriptions still to
fetch, and `obj.excluded` counts excluded entries. The preview does not query providers.

If `obj.problem` is present, the panel withholds the links. Check the reason before
changing access.

| Problem | What to check |
| --- | --- |
| `access` | The client must exist, be enabled, have time remaining and be within quota. |
| `emptyFilter` | Compare the client's assignments with the approved connections. A chain needs both its exit and its relay. |
| `filterRules` | Check the template for unsupported directives, cycles or a name missing from the filtered list. |
| `reapprove` | A previously approved connection no longer matches its signature. Review the current parameters and approve it again. |

If only some connections need approval, the remaining links can still be available.
Check `obj.issues` for `filter:reapprove`. The optional `obj.experimentalAWG` flag calls
attention to personal AWG, WARP AWG 3 settings or `refresh-server-ip-interval`. Verify these settings in the
app. The warning leaves the YAML unchanged. Public download errors omit these details.

See [previewing and saving a draft](api.md#shadowrocket-preview) for the form fields.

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

Only a successful GET of the server list updates the client's last download time for
Shadowrocket. Fetching the rules or opening the installation page leaves it unchanged.

<a id="server-selection"></a>

<a id="topic-3"></a>

## Server selection and limits

The panel collects the client's enabled local inbounds, confirmed node assignments
(including group access), external connections, personal WG/AWG and published WARP registrations. Repeated
names get numeric suffixes. Check the client card for skipped entries.

A WARP-only group never receives a direct entry for the restricted node. To publish it
through WARP, [assign a Shadowrocket chain](#warp-awg-relay). A Clash chain has no effect
on this list. Other eligible connections remain available.

Each remote subscription contributes up to 2,000 usable servers. The limit does not affect the
next source. External JSON outbounds and decoded VMess links allow 16 levels of nesting,
counting the root object. This limit does not apply to local or node `OutJson` metadata. The
YAML omits `metadata`. A single ALPN string becomes a one-item list. Lists keep their order and
must contain only strings. The panel reads local and confirmed node assignments after remote
downloads.

A server-list GET can return an empty list or an error. The difference matters when
checking a client's access.

| Situation | Result |
| --- | --- |
| Some entries cannot be converted, but others are valid | HTTP 200 with the usable entries in publication order, provided the rules still resolve. |
| No active assignments or registration still pending, no conversion errors, filter off | HTTP 200 with `proxies: []`. |
| Conversion errors leave no usable entries, including a provider returning HTML with HTTP 200 | HTTP 400. |
| Filter on and no eligible entries remain after loading sources, or required rules cannot be resolved | HTTP 400. |

The panel never substitutes an old list. The app can keep a cached copy.

### Publication limits

Open **Settings → Shadowrocket Subscription → Publication limits**. The filter starts off.
It applies to all Shadowrocket clients after assignment, group and chain checks. Adding
a row cannot grant a client access to a new server. Enabling the filter with no rows blocks
downloads at existing URLs as well.

- Select a client and approve each connection you intend to publish. The source identifies
  a particular node and inbound, local inbound, external source, personal WG/AWG or WARP profile. The panel
  also checks the endpoint, protocol, transport, TLS and role. A signature covers options
  such as SNI, WebSocket path, certificate verification and UDP. Changing a display name
  cannot grant access. Managed credentials and registration keys can rotate within an
  assignment.
- For a chain, approve the VLESS exit (EXIT) and the matching WARP relay (HOP). A standalone
  WARP approval does not cover the relay role. If the relay is unavailable, the exit is
  omitted. The user can still select the relay separately.
- For an external subscription, click **Load source** to inspect one assigned URL.
  The list of approvals stores an identifier for the exact URI. Each client already assigned
  that URI can use the same approval. Reordering links has no effect. A new URI requires
  new approvals.

With the filter on, a list GET fetches only approved sources, follows no redirects and
checks each returned connection. Ordinary previews, HEAD requests, the installation page
and the rules file do not contact providers. A deferred source can suffice for those
requests when no named dependencies are missing. The final number of servers is known
only after a GET.

### Check a draft before publishing

Click **Apply** in the visual editor to copy the draft rules and chains to Settings.
Two checks run at different stages.

1. With limits on, the panel checks the template before saving. Use supported `[General]`
   options, simple rules and static `select` groups. The first incompatible line is shown
   even before a client is selected. For example, `fallback`, `url-test`, remote rule sets
   and inline `[Proxy]` entries block saving. These restrictions apply only to the filter.
2. Choose a client in **Client preview**. Names must resolve using built-in policies, groups
   and connections available to that client without fetching a provider. Missing targets,
   cycles or unsupported directives produce `rules:filter.target` in the preview. Check
   clients with different assignments before clicking **Save**.

Resetting panel settings preserves the filter. If the signing key changes, review the
connections and approve them again. For personal profiles a new key also changes
the source identifier. A client with only these profiles may see `emptyFilter` until
you approve the current entries again.

During review, static links keep their names first. Personal profiles take priority
over names from dynamic feeds. An external feed with the same label receives a
numbered name. Check named rules when adding the first personal profile.

Disabling the filter leaves WARP-only restrictions
in place. Disable Shadowrocket publishing before rolling back to a version without filters.

<a id="personal-wg"></a>

### Personal WireGuard and AmneziaWG profiles

On a saved client card, open **Shadowrocket → Personal WG / AWG**. Choose a name and a
UTF-8 client file up to 64 KiB. Saving a profile takes effect independently of saving
the card. Add a separate file for each profile. Renaming retains credentials, while
replacing the file updates all of its fields. See the [profile API](api.md#personal-wg).

- Supply one `[Interface]` containing the client's `PrivateKey` and `Address`, followed by
  one `[Peer]` containing the peer's `PublicKey`, an `Endpoint` with a port and explicit
  `AllowedIPs`. Bracket an IPv6 endpoint. Include an interface address for each family
  used by routes and DNS. One /32 and one /128 are supported.
- Optional interface fields are `DNS` (IP list), `MTU` (576–9000, at least 1280 for
  IPv6), `UDP` and `RemoteDNSResolve` (requires `DNS` when enabled). The peer may specify `PresharedKey` and
  `PersistentKeepalive` (0 or `off` disables it). Optional `Reserved` goes in either
  section once as three bytes from 0 to 255. Separate list elements with commas.
  Duplicate, empty and unknown settings and commands fail the import.
- Shadowrocket YAML uses `keepalive` for the WireGuard interval. An explicit
  zero is preserved. An unset interval is omitted. The AWG option
  `amnezia-wg-option.keepalive-timeout` is independent.
- Experimental AWG interface options include `Jc/Jmin/Jmax` together or `Jc=0`,
  literal `I1` in the form `<b 0x…>`, `ContentPaddingAddition`, `RekeyAfterTime`,
  `RekeyTimeout`, `RejectAfterTime`, `KeepaliveTimeout`, `MaxHandshakeAttempts`,
  `RandomTrailers` and `DisableCookies`. Each of the six numeric settings accepts
  a single value or a range. Any of these settings or explicit flags emits `version: 3`.
  YAML output alone cannot establish compatibility with a given peer. The importer
  rejects S, H, I2–I5 and HeaderProtectionKey. Keep the original file intact until
  support for all required options is verified.

Only the owner's Shadowrocket server list receives the profile, in the direct role.
The filter checks the owner, record, published name and effective parameters including
keys. After changes, match the profile number in preview and approve the new row.
Personal profiles grant no WARP access. The panel neither provisions the remote peer
nor revokes its key. Disable the key at that peer to withdraw cached access.

**Data protection.** Use HTTPS for administration and downloads. YAML contains a
private key and any configured PSK. Protect both the file and subscription URL and
keep them out of logs. The database stores an encrypted client file. Use a protected
off-server full backup with the matching `node-provision.key` for recovery. Excluding
clients or exporting a compatibility backup omits these profiles. A database by
itself is insufficient without the matching key.

Before rolling back, save a full backup and disable publication. While still on this
version, remove personal route dependencies and all `personal.*` permissions, even
in a disabled filter. Verify legacy assignments. Older builds reject the entire
filter on an unknown source. To revert exactly to the pre-upgrade state, preserve
later changes separately and restore the original database and key with the old build.

### Revoking access

In tests on Shadowrocket 2.2.93 (3488) for macOS, both HTTP 400 and HTTP 200 with `proxies: []`
left the previous list in place across an app restart. The next nonempty update succeeded.
Changing the feed alone does not invalidate saved credentials.

Check for other group grants and confirm that each inbound applied the change. The local
core updates users and closes tracked sessions. A node needs the new access revision, but
can enforce an expiry it received before going offline. Revoke third-party access at its
source.

Removing a WARP assignment, disabling an unexpired client or exhausting a quota does not
revoke the provider key. [Request revocation](warp.md) before deleting the client if those
keys must stop working. Deletion does not start a new revocation. The panel keeps pending
requests with known provider credentials and retries them after the client is gone.

### Protocol conversion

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
| WireGuard | A personal profile or an assigned external `wireguard` URI with the client's key, public peer key and host address prefixes (/32 or /128). Supports a single endpoint, optional pre-shared key, allowed IPs, `reserved` bytes, DNS, MTU, UDP, remote resolution and keepalive. Unknown WG extensions cause rejection. Server endpoints are never used as a source of keys. |
| WARP-AWG | Existing client registrations under the active single-slot or IP-limit policy. Includes applicable IPs, peer, port, allowed ranges, reserved bytes, DNS, UDP, MTU and optional keepalive. For a domain, the list can also include `refresh-server-ip-interval`. The `amnezia-wg-option` map carries active junk parameters, `i1`, timing ranges, `version: 3` and enabled trailer/cookie options. These fields do not establish AWG 3.1 support in the app. No provider registration is initiated. |

The list contains no rules, top-level DNS section, YAML anchors or aliases. A proxy may have its own DNS fields.
Clash templates and chains are independent.

### Conversion examples

| Synthetic input | Result in this version |
| --- | --- |
| VLESS with `type=ws&path=%2Fdemo&host=edge.invalid` | Preserves `network: ws`, path `/demo` and the Host header. |
| Same link with `type=xhttp` | Skipped with `transport`. No WebSocket substitution. |
| `hysteria2://example@hy.invalid:443` | Standalone Hysteria2 entry. Adding `?keepalive=300` yields `unsupported.keepalive`. The converter has no YAML mapping for this URI parameter. |
| `dialer-proxy=hop` or `detour=hop` | Skipped with `unsupported.dialer-proxy` or `unsupported.detour`, including when the intermediate hop is missing. |

The panel does not generate WebSocket chains over XHTTP.

<a id="warp-awg-relay"></a>

<a id="topic-4"></a>

## Route a VLESS connection through WARP-AWG

1. Open **Settings → Shadowrocket Subscription → Visual editor → Chains**. Choose a
   WARP-AWG profile with AmneziaWG and UDP enabled. Select local VLESS inbounds, managed
   nodes, or both. The select-all control applies to available items in that field.
2. Choose **Nodes for all** to require WARP for every client assigned to a node.
   **WARP-only nodes** applies only to clients in groups marked WARP-only on that node.
   Manually assigning the same node does not lift this restriction. Local inbound bindings
   apply to all clients assigned to those inbounds.
3. Click **Apply**, then **Save**. Refresh the server list and select the VLESS entry
   marked `[EXIT …]`. The expected path is **Shadowrocket → WARP-AWG → VLESS**.
   Each eligible registration produces its own VLESS entry. Its `dialer-proxy` must match
   the exact published relay name. The rules URL stays the same.

One profile can serve several destinations. Each destination can belong to one profile
across both lists. When moving a node, remove the old selection and save both edits together.
A node assignment covers all its inbounds. Only VLESS over WebSocket without TLS, carrying
TCP, is eligible. Mandatory UDP, `flow`, packet encoding, additional encryption and nested
dependencies are unsupported. The panel checks the original inbound and the result after
applying client settings. It skips incompatible entries without a direct fallback.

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

### Missing registrations and changes to assignments

If the client has no usable registration, the panel omits the dependent VLESS entry.
Other usable entries remain available. Before returning the YAML, the panel rechecks the
affected bindings, node modes and published registrations. If they changed during the
request, the panel can return HTTP 400. Check the new assignments and refresh again.

Both chain settings start as `[]`. Assignments use profile and destination IDs, so renaming
an item preserves its links. If a destination is offline, keep its ID pair unchanged while
editing other rows. New or changed pairs must pass validation. Duplicate settings or
malformed lists block chain edits. Back up the database before repairing the assignments.

Remove a binding before deleting its profile or target. On the next refresh, ordinary
groups can regain direct access. WARP-only groups still require a chain. Changing this
setting preserves credentials, quotas and counters. A general settings reset preserves
both chain lists. Before downgrading to a version that ignores them, stop publishing or
withdraw the affected assignments.

<a id="install-and-refresh"></a>

<a id="topic-5"></a>

## Install, refresh and troubleshoot

1. Under **Add subscription**, click **Open Shadowrocket**. Check the imported servers in
   the app. If necessary use **Copy link** and paste the address into a new subscription.
2. Return to the page and tick **I checked the server list**. If a template is available,
   open Shadowrocket under **Add configuration** or add the rules URL manually as a remote
   configuration. Check the active file before replacing it. The page cannot confirm import
   or start the VPN.
3. In Shadowrocket, select the downloaded file in **Config** and set **Global Routing**
   to **Config**. Test the first matching rule and the final fallback.
4. Refresh the server list after assignment changes. Refresh the remote configuration after
   rule changes. Check the selected server and routing after each update.

Keep personal credentials and scripts out of the shared template. The panel does not fetch
its URLs or execute embedded code, but the app may do so. Verify how `PROXY` uses the
selected server. Named servers can be missing from some clients' lists.

For missing entries, check the client card, assignments, applied node state, active WARP
registrations and external sources. For failed updates, check the public path, access,
certificate, DNS and reachability through the selected proxy. The panel adds no global bypass.
Native backups retain these settings. Export for the original S-UI omits them.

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
| Manually prepared YAML with a missing relay | The app could connect directly to the exit. |
| HOP selected manually | Selection survived an unchanged refresh and restart. |
| HTTP 400 or `proxies: []` | Earlier entries remained cached across restart. The next nonempty update succeeded. |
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
