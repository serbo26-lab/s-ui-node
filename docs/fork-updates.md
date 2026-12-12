# Fork release source

[English](fork-updates.md) | [Русский](fork-updates.ru.md)

The current upstream base is S-UI 1.6.10 with sing-box 1.14.7. Upstream restore progress and
stale-page protection also apply to node-aware backups. The pinned QUIC dependency retains
atomic user updates for node hot reloads.

Panel release discovery, archive downloads, the installer and the management script use
[serbo26-lab/s-ui-node](https://github.com/serbo26-lab/s-ui-node). There is no fallback to
upstream S-UI releases. The frontend displays the fork repository in the update dialog and
rejects foreign release-note links.

`service/update.go` defines the shared repository, API, release-page and download URLs.
`install.sh` and `s-ui.sh` use the same fork. Installers and management scripts are fetched
from the selected release tag. The web updater requires SHA256SUMS and verifies the archive
before replacement. The current shell installer also verifies published checksums, but
permits installation without verification when the checksum file returns HTTP 404. Other
download failures or a checksum mismatch abort installation.

`api/checkUpdate` caches a successful lookup for six hours and retries a failed lookup after
thirty minutes. No published release, an invalid release response or an unreachable GitHub
endpoint yields no update offer. Dotted numeric release tags retain their existing
version-comparison behavior; a development build is not itself a published release.

The native systemd update stages verified files before replacing the running installation.
Docker and manual installations use their existing update paths. Node agent bundles may be
delivered with the panel, but remote agents update only on an administrator's explicit
command. This policy is unchanged.

The frontend uses NODES as the default theme for a new browser profile. Existing theme
preferences are preserved. Its S-UI Nodes wordmark reuses the original S/box symbol;
original author and license credits remain in the README.

Installation commands and the first independent release remain unpublished until release
naming and distribution are agreed.
