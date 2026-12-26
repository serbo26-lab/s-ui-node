# APIV2 integration guide

[English](api.md) | [Русский](api.ru.md)

<!-- navigation -->
[Overview](../README.md) · [All guides](index.md)
<!-- /navigation -->

<!-- contents -->
**Contents**

1. [Establish a read-only check](#topic-1)
1. [Ordinary client operations](#topic-2)
1. [Conditional client operations](#topic-3)
1. [Failure and concurrency decisions](#topic-4)
1. [Core, settings and browser boundaries](#topic-5)
1. [IP policy and WARP](#topic-6)
1. [Node administration in this build](#topic-7)
1. [Additional administrative routes](#topic-8)
<!-- /contents -->

Use the token API of S-UI Nodes 1.7.0. The ordinary routes exchange native panel objects. Conditional routes protect changes to an existing client. The bot can use either mode. A session in a browser uses another API. There is no separate API registration for a customer.

<a id="topic-1"></a>

## Establish a read-only check

1. In **Admins → Token → Add**, enter a lifetime in **whole days**. Enter `30` for 30 days or `0` for no expiry. For a positive value the panel saves `expiry = UnixNow + days × 86400`, an absolute timestamp in seconds. A client's fixed `expiry` already takes Unix seconds. Never pass that timestamp to the token form. Treat the token as administrator access. For the bot first complete [installation steps 2–4](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/install.md#topic-2), then issue and save the token once in step 5. If the file exists, use it for the check. Test a replacement before revocation.
2. Take the actual HTTPS panel root, including its web path, then append `apiv2/`. For `https://panel.example.test:2095/app/` use `https://panel.example.test:2095/app/apiv2/`. Check the certificate and host. Do not follow redirects, forward the header to another site or log response bodies.
3. On the integration host, as that account, run the following from any directory with Bash, curl and jq. Replace both values. The last line prints only a count. Keep shell tracing off.

```bash
set -euo pipefail
api=https://panel.example.test:2095/app/apiv2
token_file=/etc/s-ui-node-bot/panel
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

The header is `Token`. Two actual HTTP 200 shapes on an empty installation follow. The second fails authentication. Check the HTTP status first, then require well-formed JSON, `success == true` and the expected type and identity inside `obj`. The message is diagnostic and may vary. A login page, an empty body or a missing key is a failure. Never interpret a failed directory read as zero customers.

```json
{"success":true,"msg":"","obj":{"clients":[]}}
```

```json
{"success":false,"msg":": invalid token\n","obj":null}
```

<a id="topic-2"></a>

## Ordinary client operations

Paths below are relative to the APIV2 root. Use positive decimal IDs. `GET clients` returns a compact array under `obj.clients`. For full cards send `GET clients?id=1` or `GET clients?id=1,2`. Check every ID, duplicates and missing rows. Protect credentials, links and personal fields. For applied node links use `GET node-links?id=1`. Its result is an array of `remark` and `uri` objects, possibly empty. Do not copy these rows into stored links.

`GET load` publishes `subDeliveryFormats` (plain, happ, clash, json, plus shadowrocket when publication is available).
`subImportFormats` remains the separate capability for browser import pages.
Full client detail may include `subscription_fetches`, a map of format to Unix
seconds; zero means no successful issuance recorded since tracking started.
Only successful configuration GET responses count, including app refreshes
and native UA negotiation; HEAD, install pages, failed requests and previews
do not count. The map is absent if unavailable and omitted from compact lists.
One row per client/format is retained; a client deletion removes its rows.
No actual app use, installation or traffic is inferred. For Shadowrocket, only
successful server-list YAML GET responses count; rules and installation-page
requests do not.

Authenticated `POST apiv2/shadowrocketPreview` (browser `POST api/shadowrocketPreview`)
accepts form fields `id` for the client and optionally `policy` with draft JSON and `inspect`
with one `sub.…` identifier from `obj.sources`. Omit URLs, files and query parameters.
Read `count`, `excluded`, `deferred`, `issues`, `sources`, `candidates` or `problem` from
the result. Copy complete `candidates[].rule` objects to the `allow` list of the version 1
`subShadowrocketFilter` JSON string. Changes require `settingsBase`. Omit all three draft fields to use the saved rules and chains.
To preview unsaved changes, send `template` (the .conf text, possibly empty), `chains` and
`warpOnly` (JSON arrays) together. Only explicit `inspect` reads an assigned source once.
Preview never creates registrations.

To check a template against publication limits without choosing a client, send only
`checkTemplate` with the .conf text (empty to clear). For a valid document, `obj.line` gives the first
unsupported line, counting from 1. Zero means that the syntax passed. Use the client preview
to check whether named targets are available.

For Shadowrocket, use [`GET shadowrocket/links?id=1`](shadowrocket.md#admin-link-preview) under
APIV2 with the usual token. The response contains available `servers`, `rules` and `install`
addresses; do not derive the signed rules URL from the client name. A disabled or inaccessible
subscription returns a `problem` without addresses. Empty rules or disabled quick import omit
the corresponding address. Treat these URLs as credentials and never log them.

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

Browser search, filters and pagination never constrain the token API. The bulk editor takes a directory snapshot on open. All selects every row in that snapshot, groups select their members and individual selection uses IDs. API bulk edits and deletes affect the submitted IDs only. Omit `enable` in a technical `editbulk`, set `preserveTraffic=true` and check the returned state. In the revised UI the activation switch defaults off and only sends `true` for eligible targets when requested. An explicit `false` is an administrative disable. Deletion invalidates links and cannot undo a payment. The global reset covers the live directory, including hidden and newly added clients. It clears usage, carries it into totals and releases only unexpired quota pauses in the revised panel. Saving `trafficAge=0` deletes all stored chart history. API clients must obtain confirmation themselves.

**Preserving the reason for suspension**

| Write path | How to preserve access state | How to change it |
| --- | --- | --- |
| Browser card, `edit` with the current `clientBase` | An unchanged `enable` without `enableExplicit=true` echoes the saved state. A note or assignment change keeps a quota pause. | A different value or a switch event with `enableExplicit=true` overrides the pause. Switching on and back to off submits an administrative disable. |
| Token `save`, full `edit` without a browser base | Supply the required card fields and omit `enable`. | Any supplied boolean expresses intent. Even an unchanged `false` makes the suspension administrative. |
| `editbulk` via `save` or `saveClientIfCurrent` | Omit `enable` on each technical patch. The conditional form accepts one row. | A supplied boolean is explicit. `enableExplicit` is unnecessary here. Resetting bulk counters alone does not request activation. |

Use `preserveTraffic=true` to retain the server's current counters and totals. With the flag absent or false, two zero counters request a rollover into totals. Omitted counters in a full edit can also decode as zero. On a full-card reset with no activation instruction the panel can release an unexpired quota pause. A manual or unknown suspension persists. `QuotaPaused` is internal and absent from JSON. A change to the reason alone invalidates both edit revisions. On HTTP 412 reread and review before retrying.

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
| Timeout, interrupted reply, malformed result or intermediary error | Record an unknown outcome. Reconcile ownership, version, target values, counters and financial evidence before considering any new write |

Reads of state can be repeated with bounded backoff. A revision is a precondition, not a payment or idempotency key. A second action can still be valid if the first left the same state. Keep one durable attempt record per business operation and stop for review if readback cannot establish the result. The sample uses curl `-f` to stop on HTTP errors. In an integration capture the status separately before decoding any body.

<a id="topic-5"></a>

## Core, settings and browser boundaries

- `GET config` returns `obj.config` and `obj.configStamp`. Send the original stamp in the separate form field `configBase` with `POST save`, `object=config`, `action=set` and the entire edited JSON configuration in `data`. Omission allows an unguarded overwrite. If the panel reports `the config was changed since this page loaded it`, reload and reapply only reviewed edits.
- From 1.7.0, request `rules`, `dnsservers` and `dnsrules` separately. Keep the
  remaining DNS and routing parameters in `config`. Preserve rule order and
  submit the original `stamp` when editing a row. Include `configBase` for a
  `rules/import` that updates the base config. On conflict reload the affected
  data and review the differences.
- `GET settings` returns the settings. `POST save` with `object=settings`, `action=set` takes a JSON object of changed fields in `data`. Serialize administrative writes and confirm persisted values and restart requirements. For a guarded write, use `GET settings?settingsBase=1`. Read values from `obj.settings` and stamps from `obj.settingsBase`. Submit a JSON map of the original stamps for exactly the changed keys in the `settingsBase` form field. Changes to `subShadowrocketWarpOnlyChains` require this guard. On HTTP 412 `settings_conflict`, reload and reconcile changes.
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
| `GET antiabuse/clients?ids=1,2` | Status by client, 1–1000 positive IDs, comma separated |
| `GET antiabuse/events?before=42&limit=20` | Event history. Optional numeric cursor and page size 1–200, default 100; filter by `client_id`, optional `client_created_at`, and `confirmed_only=true` |
| `GET antiabuse/settings` and `POST antiabuse/settings` | Read and submit the full policy with numeric `revision`, boolean `enabled`, `default_limit`, `activity_seconds`, `transition_seconds`, `groups` array of `group`/`limit` pairs and `trusted_proxies` array of CIDR strings. Use the saved revision returned in the response |
| `GET warp/profiles` | `profiles`, `defaults` and `servers` for the editor |
| `POST warp/save` or `POST warp/delete` | Save `id` (zero for new), string `tag`, complete `options` from this build. Delete by `id` only |
| `GET warp/status?client=1` | `limit`, `source`, `assigned`, `busy`, `entries` and optional `retry_after` in Unix milliseconds. Check `published`, error, uncertainty and attempt revision |
| `GET warp/detail?client=1&profile=2&number=1` | Sensitive credentials including private material. No shared caches, analytics or logs |
| `POST warp/register` | Queue a request for `client` and `profile`. Explicit `manual:true` adds an extra registration. Review the current plan before any retry |

The following illustrates the **body only** of a confirmed retry. Submitting it could create a real device. Use a freshly read ordered plan of failed slots, copy each actual `revision` where supplied and send `uncertain` explicitly even when false. Do not reuse the example value.

```json
{"client":1,"profile":2,"manual":false,"retryPlan":[{"number":1,"uncertain":true,"revision":"example-only"}]}
```

A successful enqueue can return `{"success":true,"msg":"","obj":null}`. Poll status for completion. An outdated plan returns `{"success":false,"msg":"warp_retry_changed","obj":null}`. Refresh and reconfirm, including the risk of a second device. Empty, null, malformed or manual plans can produce `warp_invalid`. Omitting `retryPlan` selects the legacy operation. Do not omit it to force a retry. Respect the shared wait and see [WARP](warp.md) and [IP policy](ip-control.md).

<a id="topic-7"></a>

## Node administration in this build

The [route registry](../api/nodeRoutes.go) is shared with the panel. These administrator interfaces depend on the matching model and agent. Use the matched browser for provisioning, resource edits and removal. Do not send secrets to the bot. A successful response may represent only **acceptance of work**. Verify the task, applied generation and digest before declaring availability.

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
| GET `stats?resource=node&tag=7&limit=24` | Combined upload and download figures for all inbounds on the node with decimal ID `7`. A client who uses only remote nodes can have an empty `user` chart. The client's `up` and `down` counters in `GET clients?id=13` include both local and remote usage. |
| GET `sessions` / POST `closeSessions` | Optional `resource` (default `user`) and `tag` filter live connections. Form `u` names the user to disconnect |
| GET `logs` / `changes` | Optional count `c` and level `l` for logs or actor `a` and key `k` for changes. Both can reveal sensitive data |
| GET `keypairs` | Generation type `k` and type-specific `o`. Includes `ech`, `tls`, `tls-client`, `reality`, `wireguard`, `openvpn`. Output may be secret |
| GET `checkOutbound` / POST `getCertPing` | Query `tag` and `link` or form `domain` and `port`. Only use authorized destinations |
| POST `linkConvert` / `subConvert` | Form `link`, one URI or a remote subscription URL. The latter can initiate external access. Check the returned conversion before use |
| POST `maintenance` / `restartSb` / `restartApp` | Form `enable=true` stops and holds the core, `enable=false` resumes. Restarts require no fields and can interrupt service |
| POST `resetTraffic` | No fields. Resets **all** clients' current traffic. Take a backup and reconcile quota consequences first |
| GET `getdb` / POST `importdb` | Database bytes by default, ZIP with `format=archive`. Optional comma-separated `exclude`. For compatibility use `format=sui-report` then `format=sui` with `confirm`. Multipart file `db` replaces state. Back up, isolate and check `clearedTls`, `panelMoved` and `panel` before reconnecting |

Continue with [restore precautions](operations.md), [compatible export](backup-compatibility.md) or [bot installation](https://github.com/serbo26-lab/s-ui-bot-node/blob/main/docs/install.md). Compare the [actual handler](../api/apiV2Handler.go) before targeting a different build.

## Local inbound credentials

The inbounds response includes `localCredentialTypes`. Clients may opt in to
`ensureLocalCredentials: true` on a new client or a conditional editbulk row.
Send the full list of desired local inbound IDs. Each ID must be unique,
enabled and of an advertised type. An empty list removes local assignments.
Omission of the flag keeps the existing behavior.

The panel fills missing protocol credentials using the native generator in the
save transaction, before rebuilding local links. Existing valid keys survive.
No new database fields or access rights are required.
