# Conditional client saves

[English](conditional-client-api.md) | [Русский](conditional-client-api.ru.md)

<!-- navigation -->
[Overview](../README.md) · [All guides](index.md)
<!-- /navigation -->

<!-- contents -->
**Contents**

1. [A write succeeded but the response data could not be refreshed](#topic-1)
1. [Browser edits](#topic-2)
1. [Concurrent panel settings](#topic-3)
<!-- /contents -->

The APIV2 token uses the same permissions as the existing client read and save.
`GET <apiv2>/clientForSave?id=<id>` returns a client and its opaque revision.
Fetch it immediately before a conditional change. The revision is derived from
the current row and its client extensions and is neither stored nor ordered.

For a disabled client, the conditional read also returns an opaque `pauseVersion` string and, only for a quota suspension, `quotaPaused: true` alongside `revision`. Compare the version for equality only. A new explicit disable invalidates the previous decision even if the switch was already off. A metadata patch that omits the switch does not issue a new disable. A different version calls for a fresh review. These read-only facts are neither payment timestamps nor a substitute for the full write revision.

`POST <apiv2>/saveClientIfCurrent` accepts form fields `id`, `revision`,
`action` and `data`. Select the action that matches the intended change.

| Action | Data | Native operation |
| --- | --- | --- |
| `editbulk` | One client in the standard bulk edit shape with the matching ID | Bulk edit |
| `links` | The replacement link array | Rebuild local links and write only the links column |
| `del` | Unused | Delete by ID |

The read and comparison take place in the same SQLite transaction as the native
save. A missing or changed client yields HTTP 412. A success envelope is sent
after commit. An interrupted or uncertain response still requires readback.
An HTTP 503 can indicate a busy database or a rejected native save.

Keep unrelated manual rows in the replacement link array, including entries
that share a URI. The native generator rebuilds local rows from the current
inbounds and credentials. This operation leaves the rest of the client intact.

Bulk editing keeps stored credentials, links and omitted fields. A rename updates
identities derived from the previous name and retains independent proxy logins.
The panel refreshes local rows for changes to names, remarks, credentials or
inbound selection and order. Omit the read-only `nodeinbounds` projection when
changing a group or direct node selection.

For a technical `editbulk` omit `enable` and include `preserveTraffic: true` in the single client object. A supplied `enable: false` explicitly disables access even when the previous state was already off. The browser card's `enableExplicit` flag does not change this rule. Sending two zeros without traffic preservation requests a rollover. A bulk rollover by itself leaves the access state in place. The panel tracks the cause of a quota pause internally and includes it in the revision. No client registration is required. After a lost response matching values alone cannot establish who wrote them. See the [write paths](api.md#topic-2).

A reset advances the internal [quota boundary](nodes-maintenance.md#topic-10) even
if the visible counters are already zero. Both the API and browser revisions then
change. After HTTP 412 fetch the card again and reassess the change. Omitting both
counters in a bulk patch leaves the boundary intact. For a renewal or plan change
that should keep usage, explicitly set `preserveTraffic` to true.

**Renewals across a due cycle.** A detailed client read can show
`usageCycleOpen: true` while `nextReset` is still due. The statistics writer or
a later manual reset already opened the period. Preserve both counters when
advancing the date. If the cycle is due and unopened, an `editbulk` row can
send `scheduledReset` equal to the observed old `nextReset` (Unix seconds), both
counters zero, and a future `nextReset`. The panel validates the previous
schedule and carries usage into totals once at the latest elapsed boundary.
A changed schedule requires a new read. Omit `scheduledReset` for manual
resets and ordinary edits. Deploy the updated panel before the matching bot.
Older panels may ignore the additional field.

When a renewal advances a due quota into the future and the new period is open, the panel refreshes the users of the affected local inbounds. A client excluded at the previous limit can reconnect using the same profile without waiting for a background job or restarting the core. Manual pauses still apply.

<a id="topic-1"></a>

## A write succeeded but the response data could not be refreshed

After committing a change, `save` and `node-groups` normally return updated
data. If that read fails, both panel APIs return HTTP 200 with `success: true`,
`msg: "saved_refresh_required"` and `obj: {"reloadRequired": true}`. Keep
the previous view until a fresh GET succeeds. Never resend the write just
to refresh a screen. When talking to older builds, check the actual state
before treating a failed response as proof that no change took effect.

<a id="topic-2"></a>

## Browser edits

The session-based panel reads `editRevision` with each client from `api/load`
or `api/clients`. The compact list omits credentials and links. Its revision
still covers those values, the client access generation, the editable record,
node assignments, WARP profiles and the individual IP setting. Routine traffic,
last online and the applied listener projection can change during an edit.

For `object=clients`, browser requests to `api/save` with actions `edit`,
`del`, `editbulk` and `delbulk` must send `clientBase` as a JSON object mapping
each target ID to its original revision. The panel verifies all targets in the
write transaction. Missing or stale revisions return HTTP 412 with
`msg: "client_conflict"`. No rows are saved. Review a fresh read before
retrying. Reload browser tabs after upgrading.

The APIV2 conditional write contract is unchanged. Its conditional
`revision` also tracks traffic and cannot be exchanged for `editRevision`.
Neither revision is the `changeStamp` cursor used for list polling.

See [client creation and traffic accounting](client-integrity.md) for accepted
creation IDs and the list refresh cursor.

<a id="topic-3"></a>

## Concurrent panel settings

The browser requests `GET api/settings?editor=1` for the settings form. Its
uncached response contains `obj.settings` and `obj.settingsBase`. The latter
maps each editable setting to a stamp for its current value. It includes
`warpChains`. Keep these stamps with the draft.

For `POST api/save` with `object=settings` and `action=set`, put the changed
fields in `data` and a JSON map of just their original stamps in
`settingsBase`. The write transaction checks all fields together. A stale
value or incomplete map returns HTTP 412 with `msg: "settings_conflict"`.
Reload the form and review the current values before retrying. On success
use the returned settings and stamps for the next edit.

Legacy fields still accept unstamped writes, which can overwrite concurrent edits.
APIV2 clients can request stamps with `GET apiv2/settings?settingsBase=1`
and submit them to `POST apiv2/save`. Changing `subShadowrocketWarpOnlyChains`
requires a stamp in both APIs. Older clients may omit this field or echo it unchanged.

Both APIs require a stamp to change `subShadowrocketFilter`. It also covers the current
`subShadowrocketConf`, `subShadowrocketChains` and `subShadowrocketWarpOnlyChains`.
Use a version 1 JSON string up to 512 KiB. Reload and review the draft on conflict.
Legacy clients can omit the field.
