# Clash draft preview

The authenticated panel API adds two read-only POST operations. Neither changes
stored settings, starts a core or executes draft YAML.

- `clash-preview`: `client` is an enabled client's name; `template` is its draft
  YAML. `noDefaultGroups`, `supportAll` and `defaultUDP` are request-scoped flags.
  The response contains generated `yaml`, bounded `groups` membership estimates
  and `inspectionAvailable`. Request body limit is 4 MiB; template limit is 2 MiB.
- `clash-geo`: accepts packet `ip`, `sourceIP`, `domain` and up to 32 GEOSITE
  category names. Results distinguish missing data from a known non-match.
  Request body limit is 16 KiB.

Both responses use `Cache-Control: no-store`. Preview can contain client
credentials. Parser fragments are not returned or logged on invalid preview
input. The existing session and cross-site request checks apply.

The group member form reuses `clash-preview` to obtain actual connection names
and types for an explicitly chosen client. It retains only that metadata,
keeps connections, groups and routing actions separate, and discards stale
responses. The chosen example does not bind the subscription template to a client.

Preview shares source selection and conversion with regular subscriptions,
including local inbounds, nodes and existing external links. A client's external
subscriptions may be fetched by that established source path. The template's
own provider URLs and paths are not loaded. Invalid draft YAML is rejected
before external source selection. Request options do not mutate global settings.

Native `include-all` / `include-all-proxies` filtering is left to the client core
instead of also inserting the same filtered names on the server. Legacy S-UI
filter expansion and explicit members remain available. Membership inspection
is a bounded estimate, not core execution; external providers and unsupported
regular expressions are marked incomplete. Explicit names are not removed.

For optional offline geography, set `SUI_CLASH_GEODATA_DIR` to a trusted directory
containing `geoip.metadb` and/or `GeoSite.dat`. Each file must be regular and at
most 64 MiB. Files are loaded once per panel process; restart after replacing
them. The API cannot select paths or download databases. Without these files
the constructor still works, and geography remains unknown unless supplied
manually. GEOSITE attributes and unsupported database schemas remain unknown.
This lookup follows the Mihomo MMDB profile; other client profiles may differ.
