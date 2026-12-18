# Backup compatibility

[English](backup-compatibility.md) | [Русский](backup-compatibility.ru.md)

The fork accepts original S-UI SQLite backups through the normal Restore action. Supported
client IDs, credentials, local inbound assignments, settings and traffic counters are
retained. The additional node and IP-control tables are initialized without inventing node
assignments. Import replaces the current database; it does not merge two installations. The
backup brings its own panel and subscription addresses. A backup should be restored into a
separate environment or during a controlled switch from the old installation.

Use **Export for S-UI** in Backup to produce a database for original **S-UI 1.6.11**. This
creates a new SQLite file from a consistent read snapshot using the target schema,
independently of the fork's database models. The source database is not changed. Other
target releases are not promised by this export.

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

The export preserves the `trustedProxies` setting, including an explicit empty list.
Review the proxy addresses before restoring on a different network. If the setting is
absent, the target panel trusts only loopback proxies.

SQLite stores certificate paths, not the contents of those files. Certificates, private keys
and other referenced files must be transferred separately where needed. Missing web/sub TLS
files follow S-UI's normal restore behavior: those TLS settings are cleared, and the restore
result shows the resulting panel address. This does not recover the certificates of local
VPN listeners.

The existing SQLite export and full fork ZIP remain available. Full ZIP also contains the
key needed to restore encrypted node state. Their current restore and replay protection are
unchanged. Backups and compatibility exports contain private credentials and belong outside
source repositories and public artifacts.

The compatibility schema is pinned to upstream commit
`6c0724a2115c018aba905899acd70ad0f6bf03ad`. The schema generator reads the panel and
core versions from that commit. Export requires the original sing-box 1.14.9 module.
Recheck compatibility and regenerate the schema when changing the target core.

The installation name, services and paths are unchanged. Side-by-side
installation of both panels on one VPS is a separate, deferred feature.

## WARP-AWG

Normal fork backups include [WARP-AWG](warp.md) profiles, assignments, chains and sensitive device credentials. Export for original S-UI omits these tables. Excluding clients also excludes their WARP assignments and credentials.
