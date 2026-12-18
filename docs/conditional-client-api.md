# Conditional client saves

The APIV2 token uses the same permissions as the existing client read and save.
`GET <apiv2>/clientForSave?id=<id>` returns a client and its opaque revision.
Fetch it immediately before a conditional change. The revision is derived from
the current row and its client extensions and is neither stored nor ordered.

`POST <apiv2>/saveClientIfCurrent` accepts form fields `id`, `revision`,
`action` and `data`. The available actions are:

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

Renewals continue to use S-UI's normal counter rules. Sending zeros on a checked
card with two zero counters does not change those counters or their lifetime
totals. The older endpoints keep their original protocol and semantics. There
are no schema changes or client registration steps.
