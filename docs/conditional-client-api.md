# Conditional client saves

[English](conditional-client-api.md) | [Русский](conditional-client-api.ru.md)

The APIV2 token uses the same permissions as the existing client read and save.
`GET <apiv2>/clientForSave?id=<id>` returns a client and its opaque revision.
Fetch it immediately before a conditional change. The revision is derived from
the current row and its client extensions and is neither stored nor ordered.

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

For edits that should keep traffic, include `preserveTraffic: true` in the
client object. This request-only field protects counters that grew after the
form was opened. To request a reset, omit it and send zero for both counters.
After a lost response, matching values alone cannot establish who wrote them.

Renewals follow normal S-UI counter rules. Sending zeros on a checked
card with two zero counters does not change those counters or their lifetime
totals. The request fields on the older endpoints are unchanged. There
are no schema changes or client registration steps.

## A write succeeded but the response data could not be refreshed

After committing a change, `save` and `node-groups` normally return updated
data. If that read fails, both panel APIs return HTTP 200 with `success: true`,
`msg: "saved_refresh_required"` and `obj: {"reloadRequired": true}`. Keep
the previous view until a fresh GET succeeds. Never resend the write just
to refresh a screen. When talking to older builds, check the actual state
before treating a failed response as proof that no change took effect.
