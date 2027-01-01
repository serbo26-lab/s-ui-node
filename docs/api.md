# APIV2 integration guide

[English](api.md) | [Русский](api.ru.md)

<!-- navigation -->
[Overview](../README.md) · [All guides](index.md)
<!-- /navigation -->

<!-- contents -->
**Contents**

1. [Establish a read-only check](#topic-1)
1. [Ordinary client operations](#topic-2)
1. [Shadowrocket preview](#shadowrocket-preview)
1. [Conditional client operations](#topic-3)
1. [Failure and concurrency decisions](#topic-4)
1. [Core, settings and browser boundaries](#topic-5)
1. [IP policy and WARP](#topic-6)
1. [Node administration](#topic-7)
1. [Additional administrative routes](#topic-8)
1. [Local inbound credentials](#local-credentials)
<!-- /contents -->

Use `apiv2/` with an administrator token. Browser sessions use `api/`. Read the current client record before editing it. The [conditional endpoints](conditional-client-api.md) reject an update if another writer has changed the record.

<a id="topic-1"></a>

## Establish a read-only check

1. In **Admins → Token → Add**, set the lifetime in whole days. Enter `30` for 30 days or `0` for no expiry. The panel converts a positive value to Unix time in seconds. Client `expiry` already uses seconds. Save the token in a private file readable only by the calling account. When rotating it, test the replacement before revoking the old token.
2. Take the actual HTTPS panel root, including its web path, then append `apiv2/`. For `https://panel.example.test:2095/app/` use `https://panel.example.test:2095/app/apiv2/`. Check the certificate and host. Do not follow redirects, forward the header to another site or log response bodies.
3. On the integration host, as that account, run the following from any directory with Bash, curl and jq. Replace both values. The last line prints only a count. Keep shell tracing off.

```bash
set -euo pipefail
api=https://panel.example.test:2095/app/apiv2
token_file=/etc/s-ui/panel.token
test -s "$token_file" && test ! -L "$token_file" || exit 1
set +x
panel_request() {
  local token
  token=$(cat -- "$token_file") || return 1
  [[ $token =~ ^[a-zA-Z0-9]+$ ]] || return 1
  curl --proto '=https' --connect-timeout 5 --max-time 25 -fsS \
    --header @<(printf 'Token: %s\n' "$token") "$@"
}
panel_request "$api/clients" |
  jq -e 'select(.success == true) | .obj.clients | select(type == "array") | length'
```

The panel can return HTTP 200 for either an empty client list or an invalid `Token` header. The examples below show both responses. Check the HTTP status first, then require well-formed JSON, `success == true` and the expected type and identity inside `obj`. The message is diagnostic and may vary. A login page, an empty body or a missing key is a failure. A failed request tells you nothing about the number of clients.

```json
{"success":true,"msg":"","obj":{"clients":[]}}
```

```json
{"success":false,"msg":": invalid token\n","obj":null}
```

<a id="topic-2"></a>

## Ordinary client operations

Paths below are relative to the APIV2 root. Use positive decimal IDs. `GET clients` returns a compact array under `obj.clients`. For full cards send `GET clients?id=1` or `GET clients?id=1,2`. Check every ID, duplicates and missing rows. Protect credentials, links and personal fields. For applied node links use `GET node-links?id=1`. Its result is an array of `remark` and `uri` objects, possibly empty. Do not copy these rows into stored links.

`GET load` lists subscription formats in `subDeliveryFormats` (`plain`, `happ`, `clash`,
`json` and, when available, `shadowrocket`). `subImportFormats` lists the apps with
installation pages.

A full client card can include `subscription_fetches`. Each value is the Unix time in
seconds of the last successful configuration GET for that format. Zero means no successful
download has been recorded. The field is absent from compact lists and when the data is
unavailable. Deleting the client removes the records.

Automatic refreshes and requests that select a format by User-Agent count as downloads.
HEAD, previews, installation pages and failed requests do not. For Shadowrocket, only the
server list counts. A download does not establish that the app was installed or used.

Before sending a plain, Happ, Clash or JSON subscription with node entries, the panel
rechecks the client's access, node assignments and the group's WARP-only settings.
If any of these changed during generation, the panel discards the result. Request the
subscription again to get the current configuration.

`POST save` uses `application/x-www-form-urlencoded`. Send three form fields, `object=clients`, `action` and `data`. The last field is one JSON value encoded once as form data. A successful response normally contains refreshed collections.

| Action | JSON in `data` | Effect |
| --- | --- | --- |
| `new` / `addbulk` | One object / array of objects | Create with distinct names and absent or numeric zero `id`. Read back by identity |
| `edit` | Full card with ID | Replace editable data. Never resubmit the compact list |
| `editbulk` | Array of edits with IDs | Update selected clients. Preserve counters explicitly |
| `del` / `delbulk` | Numeric ID / array of IDs | Destructive, without a revision check. Prefer a conditional delete |

**Isolated example only.** This creates a disabled client with no access path and a 1 GiB quota. Use a disposable database. Do not run twice. Check the returned list and read the selected ID again.

```bash
sample='{"enable":false,"name":"example-basic","inbounds":[],"config":{},"links":[],"direct_nodes":[],"volume":1073741824,"group":"LabBasic","remark":"Example"}'
panel_request "$api/save" --data-urlencode object=clients \
  --data-urlencode action=new --data-urlencode "data=$sample" |
  jq -e 'select(.success == true) | .obj | keys'
```

Use boolean `enable`, string `name`, `group` and `remark`, non-negative integer byte counts `volume`, `up` and `down`, Unix seconds for fixed `expiry`. Zero volume or expiry removes that limit. Keep the native types of `delayStart`, `autoReset`, `resetDays` and `nextReset`. Review [client invariants](client-integrity.md) before changing any clock or counter. `config` holds protocol settings. `inbounds` selects local IDs. Keep `links` in order. Change `direct_nodes` deliberately, including an explicit empty array to clear. Read the [assignment rules](nodes-model.md) for `nodes`, `group_nodes` and `nodeinbounds`. Omit projections and unrelated assignments, `ip_control` and `warp_profiles` on a targeted change.

Browser search, filters and pagination do not limit APIV2. The bulk editor takes a snapshot
of the client list when opened. **All** selects that snapshot. Group selection includes its
members. Bulk API changes affect only the submitted IDs.

For a bulk edit that should leave access and usage unchanged, omit `enable` and set
`preserveTraffic=true`. The bulk editor sends `true` only for eligible clients when the
administrator requests activation. An explicit `false` disables access. Deleting a client
invalidates their subscription links.

A global reset includes clients hidden by filters or added since the editor opened.
It moves current usage into totals and releases quota pauses only for unexpired clients.
Saving `trafficAge=0` deletes chart history. Ask for confirmation in the integration.

**Preserving the reason for suspension**

| Write path | How to preserve access state | How to change it |
| --- | --- | --- |
| Browser card, `edit` with the current `clientBase` | An unchanged `enable` without `enableExplicit=true` echoes the saved state. A note or assignment change keeps a quota pause. | A different value or a switch event with `enableExplicit=true` overrides the pause. Switching on and back to off submits an administrative disable. |
| Token `save`, full `edit` without a browser base | Supply the required card fields and omit `enable`. | Any supplied boolean expresses intent. Even an unchanged `false` makes the suspension administrative. |
| `editbulk` via `save` or `saveClientIfCurrent` | Omit `enable` on each technical patch. The conditional form accepts one row. | A supplied boolean is explicit. `enableExplicit` is unnecessary here. Resetting bulk counters alone does not request activation. |

Use `preserveTraffic=true` to retain the server's current counters and totals. With the flag absent or false, two zero counters request a rollover into totals. Omitted counters in a full edit can also decode as zero. On a full-card reset with no activation instruction the panel can release an unexpired quota pause. A manual or unknown suspension persists. `QuotaPaused` is internal and absent from JSON. A change to the reason alone invalidates both edit revisions. On HTTP 412 reread and review before retrying.

<a id="shadowrocket-preview"></a>

## Shadowrocket preview

Call `GET shadowrocket/links?id=1` with the APIV2 token to retrieve the client's saved
`servers`, `rules` and `install` links. The rules link requires a nonempty template and the
installation link requires quick import. Treat the URLs as credentials. If the response
contains `obj.problem` instead of links, see [link diagnostics](shadowrocket.md#admin-link-preview).

Use `POST shadowrocketPreview` under `apiv2/` or `api/` with a browser session. Send each
form field once. The endpoint rejects file uploads and query parameters. Neither preview
mode saves changes or registers WARP devices.

| Task | Form fields | Result |
| --- | --- | --- |
| Check the template against publication limits | Only `checkTemplate` with the `.conf` text. An empty string tests an empty template. | `obj.line` is the first unsupported line, counting from 1. Zero means the check found no incompatible directives. Check named targets separately for each client. |
| Preview a client | Positive `id`. Optionally send `policy` as a JSON string. | `obj.count`, `excluded`, `deferred`, `issues`, `sources` and `candidates` describe the result. Check `obj.problem` before reading them. |
| Include unsaved rules and chains | Add all three fields to the client request. Use `template` for the `.conf` text, `chains` and `warpOnly` for the two JSON arrays. | Omit all three to use saved values. Empty `template` previews a cleared file. |
| Inspect one external subscription | Add `inspect` with the `sub.…` identifier from `obj.sources[].source`. | Only this explicit action contacts the selected provider. Do not send a provider URL. |

To save approvals, copy each complete `obj.candidates[].rule` into the `allow` array of
the version 1 JSON string `subShadowrocketFilter`. Submit it through `POST save` with
`settingsBase`. If the template or either chain list changes in the meantime, reload and
review the draft before trying again.

<a id="personal-wg"></a>

### Personal Shadowrocket profiles

Use the panel session under `api/` or an active token under `apiv2/`. Read
`GET shadowrocket/wg?id=1`. Match `obj.createdAt` against the saved client. Keep
the opaque `obj.owner` and the selected profile's `obj.profiles[].id` and `revision`.
The editor returns profile metadata and a `hasPSK` indicator. It never returns keys.

Send `id`, `owner`, `profileId`, `revision` and `action` once each as form fields in
`POST shadowrocket/wg`. Use HTTPS and `application/x-www-form-urlencoded`. Send the
file contents in the request body and disable body logging.

| Operation | Fields |
| --- | --- |
| Add | `action=save`, `profileId=0`, empty `revision`, `name` and full `config` text. |
| Rename | `action=save`, current ID and revision, new name. Omit `config` entirely. |
| Replace | `action=save`, current ID and revision, name and complete new `config`. |
| Remove | `action=delete`, current ID and revision. Omit `name` and `config`. |

Check `success` and verify the resulting list. On `wgConflict` or a lost response,
reread the client and profiles before deciding whether to save. Avoid automatic
retries. In filter preview, use the candidate's `personalId` to identify a card entry.
Copy only `rule` into approvals. Only `direct` with `wireguard/udp/none` is supported.

<a id="topic-3"></a>

## Conditional client operations

1. Read `GET clientForSave?id=1` immediately before the change. Verify `obj.client.id`, ownership, previous terms and traffic. Retain the **opaque** string `obj.revision`. This also covers traffic and access generation. Do not derive or increment it.
2. Send `POST saveClientIfCurrent` in the same form encoding with `id`, `revision`, `action` and the appropriate `data`. An `editbulk` needs a **one-element** array matching that ID. A `links` write replaces the link array, preserving any manual rows you supply. A `del` targets this one ID and ignores `data`.
3. Check for HTTP 200 and `{"success":true,"msg":"","obj":true}`. Read back the exact client. After deletion the conditional read returns 404. See [conditional saves](conditional-client-api.md) for rename, manual link and traffic semantics.

In the same disposable installation, replace `1` with the ID you checked. This example changes the remark of the sample only. It refuses another client and preserves traffic. Never put a real full card into command arguments.

```bash
id=1
current=$(panel_request "$api/clientForSave?id=$id")
revision=$(jq -er --argjson id "$id" '
  select(.success == true and .obj.client.id == $id
         and .obj.client.name == "example-basic" and .obj.client.enable == false)
  | .obj.revision | select(type == "string" and length > 0)' <<<"$current")
jq -ec '[.obj.client | del(.enable,.nodeinbounds,.group_nodes,.nodes,.warp_profiles,.direct_nodes,.ip_control)
  | .remark="Updated" | .preserveTraffic=true]' <<<"$current" |
  panel_request "$api/saveClientIfCurrent" --data-urlencode "id=$id" \
    --data-urlencode "revision=$revision" --data-urlencode action=editbulk \
    --data-urlencode data@- |
  jq -e '.success == true and .obj == true'
unset current revision
panel_request "$api/clients?id=$id" |
  jq -e --argjson id "$id" '.success == true and (.obj.clients | length == 1
    and .[0].id == $id and .[0].remark == "Updated")'
```

<a id="topic-4"></a>

## Failure and concurrency decisions

| Result | Next step |
| --- | --- |
| 400 on either conditional route | Correct the positive ID or the action. The body can be empty |
| 404 on conditional read | Verify the root and the intended client's existence. Do not bind a replacement by name alone |
| 412 on conditional write | The client disappeared, the revision is missing, malformed or stale, or the bulk target differs. Discard the draft, compare a fresh card and obtain a new decision. Never fall back to ordinary `save` |
| 503 on conditional read or write | Storage problem or rejected native change. Inspect local logs, back off and read again before making any decision |
| 200 with `success:false` | Check access, input and conflicts. A stale core configuration can take this path |
| 200 with `success:true`, `msg:"saved_refresh_required"`, `obj.reloadRequired:true` | Change committed. Fetch fresh data without repeating the action |
| Timeout, interrupted reply, malformed result or proxy error | Read the record again. Compare the ID, revision, changed fields and counters before deciding whether to repeat the write. |

Retry reads with a delay and a retry limit. A revision only checks the current state. Two requests can both succeed if the first leaves that state unchanged. Keep a record of each attempt. If you cannot establish what changed, stop automatic retries. The examples use `curl -f`. In your integration check the HTTP status before decoding the body.

<a id="topic-5"></a>

## Core, settings and browser boundaries

The [panel certificate](certificates.md) is managed through the signed-in browser session. `GET api/panel-certificates` reads its state. `POST api/panel-certificates` accepts a form field `data` with the requested action. These routes are absent from APIV2. Use `node-resource` for node certificates.

The [Clash constructor](https://github.com/serbo26-lab/s-ui-frontend-node/blob/main/docs/clash-visual.md) also uses session routes. `GET api/clash/checks?id=1` returns the shared check report for one client. `POST api/clash/regex` validates patterns in the `patterns` form field. Neither operation saves the template.

- `GET config` returns `obj.config` and `obj.configStamp`. Send the original stamp in the separate form field `configBase` with `POST save`, `object=config`, `action=set` and the entire edited JSON configuration in `data`. Omission allows an unguarded overwrite. If the panel reports `the config was changed since this page loaded it`, reload and reapply only reviewed edits.
- From 1.7.0, request `rules`, `dnsservers` and `dnsrules` separately. Keep the
  remaining DNS and routing parameters in `config`. Preserve rule order and
  submit the original `stamp` when editing a row. Include `configBase` for a
  `rules/import` that updates the base config. On conflict reload the affected
  data and review the differences.
- Starting with 1.7.1, `rules` and `dnsrules` accept `enable` alongside `name`
  and `rule`. Omitting it enables a new rule and preserves the current state
  on edit. Toggling a rule changes its `stamp`.
- `GET settings` returns the settings. `POST save` with `object=settings`, `action=set` takes a JSON object of changed fields in `data`. Serialize administrative writes and confirm persisted values and restart requirements. For a guarded write, use `GET settings?settingsBase=1`. Read values from `obj.settings` and stamps from `obj.settingsBase`. Submit a JSON map of the original stamps for exactly the changed keys in the `settingsBase` form field. Changes to `subShadowrocketWarpOnlyChains` or `subShadowrocketFilter` require this guard. On HTTP 412 `settings_conflict`, reload and reconcile changes.
- `GET load` returns panel data. Poll with the last `changeStamp` or legacy `lu`. Request a full refresh without either when needed. A list cursor cannot guard an edit.
  The full response also contains `subDeliveryFormats` (native formats) and `subImportFormats`
  (installation pages); they are independent.
- The **session** paths under `api/` include `settings?editor=1` and form maps `settingsBase` and `clientBase`. A client's `editRevision` tolerates routine traffic. A tagged resource can use `deleteIfCurrent` to verify ID and tag. Browser imports use `memberRevisions`. Stale guards can produce 412 and `settings_conflict`, `client_conflict` or `resource_conflict`. Do not depend on these private editor actions in an APIV2 integration.
- `GET inbounds` (optional `id`), `outbounds`, `endpoints`, `services` and `tls` return the named collections. Native `save` uses the collection name, action and JSON data. Resource schemas depend on the protocol and build. Use the matched editor for changes, including `initUsers` on inbound creation. Keep a recoverable export before applying settings or changing a listener.

<a id="topic-6"></a>

## IP policy and WARP

These POST routes expect a single JSON object, `Content-Type: application/json`, at most 1 MiB. Unknown fields are rejected. IDs and counts are integers.

| Request | Contract |
| --- | --- |
| `GET antiabuse/groups` | Array of existing group names. Preserve spelling |
| `GET antiabuse/clients?ids=1,2` | [IP status](ip-control.md) for 1–1000 comma-separated positive IDs. `partial=true` limits `active_count` and enforcement to reporting sources. `null` means no reliable count |
| `GET antiabuse/events?before=42&limit=20` | Event history. Optional numeric cursor and page size 1–200, default 100; filter by `client_id`, optional `client_created_at`, and `confirmed_only=true` |
| `GET antiabuse/settings` and `POST antiabuse/settings` | Read and submit the full policy with numeric `revision`, boolean `enabled`, `default_limit`, `activity_seconds`, `transition_seconds`, `groups` array of `group`/`limit` pairs and `trusted_proxies` array of CIDR strings. Use the saved revision returned in the response |
| `GET warp/policy` and `POST warp/policy` | GET returns `by_ip` and `fixed_count`. POST `{"by_ip":false,"fixed_count":2}` for two registrations per client and assigned profile. The count must be an integer from 1 to 100, default 1 when omitted. POST `{"by_ip":true}` to use the client's IP limit and retain the stored count. |
| `GET warp/delay?profile=2` | `OK` reports success. `Delay` is the ICMP round-trip time to the gateway in milliseconds. The check does not use a client tunnel. |
| `GET warp/profiles` | `profiles`, `defaults` and `servers` for the editor |
| `POST warp/save` or `POST warp/delete` | Save `id` (zero for new), string `tag`, complete `options` from this build. Delete by `id` only |
| `GET warp/status?client=1` | `limit`, `source`, `assigned`, `busy`, `entries` and optional `retry_after` in Unix milliseconds. Check `published`, error, uncertainty and attempt revision |
| `GET warp/detail?client=1&profile=2&number=1` | Sensitive credentials including private material. No shared caches, analytics or logs |
| `POST warp/register` | Queue a request for `client` and `profile`. `manual:true` adds a registration in IP mode or restores a manually removed slot within the fixed count. Review the current plan before any retry |
| `POST warp/revoke` | Queue an action using `client`, `profile`, `number`, current `revision` and `action` (`remove` or `replace`). Check status for completion. |

Check `obj.i1_generators` in `GET warp/profiles` before choosing a generator.
Send the full profile to `POST warp/save` with `i1_generator_action: "set"`
beside `options`. Inside `options`, set `initial: true`, `i1_mode: "manual"`,
`custom_initial: false` and the `i1_generator` object described below.

| `i1_generator.kind` | Other fields in `i1_generator` |
| --- | --- |
| `dns_edns0` | `domain`, `query` (`A` or `AAAA`), `udp_size` (512–65535) |
| `stun_priority` | `priority` (1–2147483647) |
| `stun_fingerprint` | None |
| `sip_options` | `domain`, `host`, `port` (1–65535), `auto_ids` (boolean). If false, supply `branch`, `tag` and `call_id` as 16 hex digits each. |

The server writes the expression to `options.i1`. Omit the action to keep the
saved generator and packet unchanged. Use `regenerate` to replace a FINGERPRINT
packet or automatic SIP IDs. To leave the generator, send `clear` with AWG 2.0
enabled, specify `i1_mode` and omit `i1_generator`. I2–I5 remain independent.

When `GET warp/profiles` returns `supports_i1_modes: true`, set `options.i1_mode`
in the full profile sent to `POST warp/save`. Use `standard` for the built-in
packet or `quic` with `domain` for a custom QUIC Initial. These two choices
are stored using the existing `custom_initial` flag. To regenerate custom QUIC
without changing the domain, send `regenerate_i1: true` alongside `options`.
The server ignores this flag unless custom QUIC is active and `initial` is true.

The other modes are `dns` (`domain` and `i1_query` set to `A` or `AAAA`),
`stun` (optional `i1_software`), `hybrid`, `random` (`i1_size` in bytes)
and `manual` (one expression in `i1`). The server generates `i1` for every
mode except `manual`. The server manages `saved_quic` and `saved_quic_domain`
for Shadowrocket and restores the same packet when you return to that domain.
Omit both fields on save. If `initial` is false, an invalid manual expression
leaves the last saved I1 in place. A random block
can contain up to 1000 bytes in legacy AWG or 1350 with `version: 3`.

When `GET warp/profiles` returns `supports_initial_packets: true`, the `options` object accepts
`i2` through `i5` as optional strings. Omit a key to keep its saved value or send `""` to clear it.
With `initial: false`, the panel keeps the values but omits I1–I5 from Clash.
A failed save leaves the profile unchanged. For example, `warp_packet_i4` means an invalid I4,
and `warp_packet_gap_i4` means an earlier packet is missing. See [WARP packet formats](warp.md#initial-packets-for-clash).

This example shows the body of a confirmed `warp/register` retry. Submitting it could create a real device. Use a freshly read ordered plan of failed slots, copy each actual `revision` where supplied and send `uncertain` even when false. Do not reuse the example value.

```json
{"client":1,"profile":2,"manual":false,"retryPlan":[{"number":1,"uncertain":true,"revision":"example-only"}]}
```

A successful enqueue can return `{"success":true,"msg":"","obj":null}`. Poll status for completion. An outdated plan returns `{"success":false,"msg":"warp_retry_changed","obj":null}`. Refresh and reconfirm, including the risk of a second device. Empty, null, malformed or manual plans can produce `warp_invalid`. Omitting `retryPlan` selects the legacy operation. Do not omit it to force a retry. Respect the shared wait and see [WARP](warp.md) and [IP policy](ip-control.md).

<a id="topic-7"></a>

## Node administration

For installation, resource changes and removal, use the built-in interface. The available [node routes](../api/nodeRoutes.go) depend on the panel and agent versions. A successful response may only mean that the panel queued a job. Check its result, the applied revision and the digest on the node.

| GET path | Selection and result |
| --- | --- |
| `nodes` / `node-resources` | Current node and template bundle / resource inventory |
| `node-template-history?id=1` / `node-template-version?id=1&version=2` | Template history / snapshot. Version optional |
| `node-workspace?id=1` / `node-website-plan?id=1` | Node workspace / website plan for the node |
| `node-configuration?id=1` / `node-configuration-live?id=1` | Stored view / current agent view, both confidential |
| `node-addresses?node_id=1` | Address pool. Optional `refresh=1` requests inventory from the host |

POST uses a JSON object in form field `data`. Unless indicated otherwise, IDs, generations, revisions and versions are unsigned integers. Use the exact values read before editing. Generate one fresh request key per intent and retain it across reconciliation.

| POST path | Inputs and safeguards |
| --- | --- |
| `node-ssh-host-key` | `ip` string and `ssh_port` integer. Compare returned `fingerprint` independently before trusting `key` |
| `node-provision` | Up to 64 KiB. See [request](../nodes/provision.go) and [v2 domain options](../nodes/provision_v2.go). Use `model_version` 2, `request_key`, `action` (`install`, `recover` or `update`), `node_id`, `name`, `ip`, `ssh_port`, `ssh_user` and `inbound_template_ids`. Pin `ssh_host_key`. Provide the initial or recovery `password` privately. Include `expected_version` on changes and `domain` when needed. `replace_host_key` requires deliberate recovery |
| `node-groups` | `node_id`, `expected_revision` and complete unique string array `groups`. An empty array removes the node's group assignments. Optional `warp_only_groups` is a subset of `groups`; see the model-specific publication policy |
| `node-configuration` | Up to 8 MiB of data. `node_id`, `expected_version`, `expected_template_version`, `expected_generation`, `expected_digest`, `inbound_identities` and `config`. Keep identities from the [editor snapshot](../nodes/configuration_save.go) |
| `node-website` | `node_id`, `expected_version`, `expected_generation` and boolean `enabled` |
| `node-addresses` / `node-address-switch` | Both require `node_id` and `expected_version`. For the pool send `members` (IP and rotation choice), `automatic`, `method` and `interval_seconds`. For a switch send `ip` and UUID `request_key`. See [pool limits](node-addresses.md) |
| `node-resource` | Extra form fields `resource` (`dnsprofiles`, `domains`, `certificates`) and `action`. Use the [resource-specific schema](../nodes/resource_api.go) for save, DNS profile deletion or certificate renewal. Data limit 3 MiB |
| `node-dns-zones` / `node-resource-retry` / `node-dns-cleanup` | Discover zones by saved profile `id` or [authentication fields](../nodes/dns_zones.go). Retry with `node_id`. For cleanup review the specific `record_id` and node first. These actions can contact a provider |
| `node-agent-update` / `node-reboot` | `node_id`, `expected_generation`, `request_key` and, for update only, `target_digest`. Check signed-off package identity, [maintenance conditions](nodes-maintenance.md) and host access before submitting |

Example form values for `node-groups` are `data={"node_id":1,"expected_revision":3,"groups":["LabBasic"]}`. Success returns a refreshed bundle or a refresh instruction. A duplicate group can yield `success:false` with `node_groups_invalid`. Reload after a conflict. For `save` objects `nodes` and `nodetemplates` use [model-specific operations](nodes-model.md). Deleting a managed node can trigger remote cleanup. Back up first.

<a id="topic-8"></a>

## Additional administrative routes

These operations use the same credentials. Require the normal envelope except for successful file downloads. Restrict access to private management networks. Avoid automatic retries on any route with effects.

| Method and paths | Inputs and result |
| --- | --- |
| GET `users`, `settings`, `onlines` | Administrator records, settings or current online data |
| GET `status?r=cpu,mem,sbd` | Comma-separated selection from `cpu,mem,dsk,dio,swp,net,sys,sbd,db`. Check `sbd.maintenance` if the core is stopped |
| GET `stats?resource=user&tag=sample-a&limit=24` | Local traffic by exact client name (`user`) or tag (`inbound`, `outbound`, `endpoint`). All charts cover `limit` hours (default 100) or Unix seconds `start` exclusive to `end` inclusive. |
| GET `stats?resource=user&tag=sample-a&includeNodes=1&limit=24` | Client chart in the panel. Adds this client's recorded node traffic to local traffic. Without `includeNodes=1`, the result stays local. The response format is unchanged. |
| GET `stats?resource=node&tag=7&limit=24` | Traffic across all inbounds on node `7`. The client's `up` and `down` counters in `GET clients?id=13` include both sources even when chart history is disabled. |
| GET `sessions` / POST `closeSessions` | Optional `resource` (default `user`) and `tag` filter live connections. Form `u` names the user to disconnect |
| GET `logs` / `changes` | Optional count `c` and level `l` for logs or actor `a` and key `k` for changes. Both can reveal sensitive data |
| GET `keypairs` | Generation type `k` and type-specific `o`. Includes `ech`, `tls`, `tls-client`, `reality`, `wireguard`, `openvpn`. Output may be secret |
| GET `checkOutbound` / POST `getCertPing` | Query `tag` and `link` or form `domain` and `port`. Only use authorized destinations |
| POST `linkConvert` / `subConvert` | Form `link`, one URI or a remote subscription URL. The latter can initiate external access. Check the returned conversion before use |
| POST `maintenance` / `restartSb` / `restartApp` | Form `enable=true` stops and holds the core, `enable=false` resumes. Restarts require no fields and can interrupt service |
| POST `resetTraffic` | No fields. Resets **all** clients' current traffic. Take a backup and reconcile quota consequences first |
| GET `getdb` / POST `importdb` | Database bytes by default, ZIP with `format=archive`. For SQLite, `exclude=clients` also omits [client activity and WARP credentials](backup-compatibility.md#selective-backup). ZIP accepts only `stats` and `changes` in `exclude`. For compatibility use `format=sui-report` then `format=sui` with `confirm`. Multipart file `db` replaces state. Back up, isolate and check `clearedTls`, `panelMoved` and `panel` before reconnecting |

Before changing versions, compare the [APIV2 handler](../api/apiV2Handler.go) and check the [restore procedure](operations.md) and [export format](backup-compatibility.md).

<a id="local-credentials"></a>

## Local inbound credentials

`GET inbounds` returns the supported protocols in `obj.localCredentialTypes`. To generate
missing credentials, set `ensureLocalCredentials: true` on a new client or on the single
`editbulk` row in a conditional save. Send the complete list of local inbound IDs in
`inbounds`. Each inbound must be enabled, have a supported type and appear only once.
An empty array removes all local assignments.

The panel generates missing credentials in the save transaction before rebuilding local
links. It keeps valid keys. Omit the flag to keep the usual save behavior.
