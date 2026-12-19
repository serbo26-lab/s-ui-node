# Windows files

[English](README.md) | [Русский](README.ru.md)

<!-- navigation -->
[Overview](../README.md) · [All guides](../docs/index.md)
<!-- /navigation -->

This directory contains Windows service and build helpers inherited from S-UI. Remote node
installation supports Linux; see the [node installer](../docs/node-installer.md). Release
installation and update commands remain pending until distribution is finalized.

## Available files

- `s-ui-windows.xml`: Windows service configuration.
- `install-windows.bat`: service installation helper.
- `s-ui-windows.bat`: management menu.
- `uninstall-windows.bat`: service removal helper.
- `build-windows.bat`: CMD build script.
- `build-windows.ps1`: PowerShell build script.

## Build status

The build helpers assume a checkout layout and build flags that do not match the current
repository. The CMD script changes to this directory before looking for a frontend
subdirectory; the PowerShell script uses the caller's working directory. They also carry
their own tag lists. Review these scripts before use; they are not the supported build
instructions for this fork.

The release workflow defines the Windows targets and uses `build-tags.sh` for build
profiles. See [Contributing](../CONTRIBUTING.md) and [the release
workflow](../.github/workflows/release.yml) for toolchain details. Review service helpers
before registration and use administrator permissions only for service operations. These
files do not install Windows node agents.
