# Backup compatibility

[English](backup-compatibility.md) | [Русский](backup-compatibility.ru.md)

<!-- navigation -->
[Overview](../README.md) · [All guides](index.md)
<!-- /navigation -->

Local inbounds and services without a TLS profile store SQL `NULL` in `tls_id`. The API still reports zero. Opening a native database converts old zero references to `NULL` without changing the table layout. Saving a configuration with a missing positive TLS ID fails. Check any such links in an imported database and select an existing profile before saving. You can edit an assigned TLS profile in place. To delete it, first detach it from every inbound and service or select a replacement.

**After the reset correction**, a native database and native backup retain `clients.quota_paused`. The panel adds this internal flag on upgrade, initially false for old rows. Disabled clients with no recorded cause remain off on reset. Check them against the administrative history before enabling any. An export to original S-UI cannot carry this distinction. Retain the native snapshot and matching application for rollback.

The fork accepts original S-UI SQLite backups through the normal Restore action. Supported
client IDs, credentials, local inbound assignments, settings and traffic counters are
retained. The additional node and IP-control tables are initialized without inventing node
assignments. Import replaces the current database; it does not merge two installations. The
backup brings its own panel and subscription addresses. A backup should be restored into a
separate environment or during a controlled switch from the old installation.

**Let original S-UI finish accounting before the final snapshot.** Drain
client traffic while the source panel is still running. Check that the last
transfer appears in the source counters and that the counters have settled.
In original S-UI 1.6.11 a graceful stop before the next accounting poll
can lose the last interval. A consistent SQLite copy can only preserve
values already written. Compare current and accumulated counters after
restore, before resuming traffic.

**Check disabled inbounds before migrating.** In original S-UI 1.6.10 and 1.6.11,
the built-in backup function (`GetDb`) can mark a disabled inbound as enabled
in the exported file. Restore reads the flag from that file. To preserve the
original flags, take a consistent SQLite snapshot with `.backup` or `VACUUM INTO`.
If you only have a panel backup, restore it in isolation and compare the
inbound states with the source before exposing any ports.

Use **Export for S-UI** in Backup to produce a database for original **S-UI 1.7.0**. This
creates a new SQLite file from a consistent read snapshot using the target schema,
independently of the fork's database models. The source database is not changed. Other
target releases are not promised by this export.

Backups and compatibility reports need space for a private temporary copy
in the active database directory. The installation directory can remain
read-only when the database is stored separately.

Before download, the report lists excluded extension data, unsupported configuration and
external file references. Review that report and select Backup. If the omissions change, the
new report must be reviewed again. Blocking issues prevent download; configuration is not
silently discarded to make export pass.

Node control, node assignments, IP-control rules and their service credentials are excluded.
Local client assignments, supported credentials, manual external links and accumulated
traffic counters remain. Remote listeners are not converted to local listeners; a client
assigned only to nodes will have no local inbound in the original panel. Supported history
is retained; extension records are omitted and client history is projected onto original
client fields.

Before confirming, check the client IDs under **Omitted**. A client with an
active node assignment and no enabled local inbound will have no enabled
inbound in the original panel. The report lists each such client once,
including assignments inherited from a group. It shows the first 100 IDs in
ascending order and the number of additional affected clients. The download
requires a new review if the affected set changes, even beyond the displayed
IDs. The check concerns configured assignments. It does not test reachability,
count external links as local inbounds or change any client's access.

The API marks these entries in `omitted` with `code=extension`, `table=clients`
and `field=node_access_without_enabled_local_inbound`. The summary carries
`count` instead of `id`. To inspect all affected IDs on a consistent native
SQLite snapshot, run this read-only query before migration.

```sql
SELECT c.id FROM clients AS c
WHERE EXISTS (
  SELECT 1 FROM client_nodes AS n WHERE n.client_id = c.id AND n.active = 1
) AND NOT EXISTS (
  SELECT 1 FROM json_each(COALESCE(NULLIF(CAST(c.inbounds AS TEXT), ''), '[]')) AS a
  JOIN inbounds AS i ON i.id = a.value WHERE i.enable = 1
)
ORDER BY c.id;
```

The export preserves the `trustedProxies` setting, including an explicit empty list.
Review the proxy addresses before restoring on a different network. If the setting is
absent, the target panel trusts only loopback proxies.

SQLite stores certificate paths, not the contents of those files. Certificates, private keys
and other referenced files must be transferred separately where needed. Missing web/sub TLS
files follow S-UI's normal restore behavior: those TLS settings are cleared, and the restore
result shows the resulting panel address. This does not recover the certificates of local
VPN listeners.

Use a full ZIP to transfer the fork. It contains `panel.db` and
`manifest.json` (format 1, SHA-256 checksums), plus `node-provision.key` when
present. Keep the matching key separately if saving only SQLite. A database
containing encrypted node state cannot be restored with an unrelated key.
Keep backups and compatibility exports private.

Restore validates the archive, database and matching key before activation.
It migrates an isolated file first. A future, malformed or conflicting
schema version, failed migration or invalid checksum stops the import.
If an active reader blocks a SQLite checkpoint, let the other operation
finish and retry. Never remove live WAL files manually. After a restore
check the panel address, sign in with the restored credentials and verify
the [agent acknowledgements](nodes-maintenance.md) before sharing links.
For manual recovery see the [native guide](native-operations.md#on-failure).

The compatibility schema is pinned to upstream commit
`0ff57e83a41c1669898c59f012291188965f5a71`. The schema generator reads the panel and
core versions from that commit. Export requires the original sing-box 1.14.10 module.
Recheck compatibility and regenerate the schema when changing the target core.

The installation name, services and paths are unchanged. Side-by-side
installation of both panels on one VPS is a separate, deferred feature.

<a id="selective-backup"></a>

## WARP-AWG

Full backups of the fork contain [WARP-AWG](warp.md) profiles, assignments, chains and
private registration data. Export for the original S-UI omits these tables.

For a SQLite download, `exclude=clients` keeps WARP profiles and chains but excludes client
assignments, registrations and pending WARP revocations. It also excludes subscription
download timestamps (`subscription_fetches`) and IP limit records (`ip_control_excess`).
Exclusions affect the copy only. A ZIP archive accepts only `stats` and `changes` as
exclusions. Keep a full backup if you need to resume pending revocations after a restore.

## Personal WireGuard and AmneziaWG profiles

To move [personal Shadowrocket profiles](shadowrocket.md#personal-wg) to another server,
use a full ZIP backup. It includes both the encrypted files and the matching
`node-provision.key`. Protect the archive as carefully as the original client files.
A SQLite copy alone cannot restore the profiles on a server without that key.
Both `exclude=clients` and export for the original S-UI omit personal profiles.
