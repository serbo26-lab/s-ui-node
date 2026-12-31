# sing-quic dependency

[English](sing-quic.md) | [Русский](sing-quic.ru.md)

<!-- navigation -->
[Overview](../README.md) · [All guides](index.md)
<!-- /navigation -->

The replacement in `go.mod` pins the patched module from the [`deps/sing-quic-1.14.12`
branch](https://github.com/serbo26-lab/s-ui-node/tree/a6bf305afa49199fd2fb49a3f5ec9993d2a559e2/third_party/sing-quic).
It is based on [`bde8d2c8158b`](https://github.com/SagerNet/sing-quic/commit/bde8d2c8158b)
and publishes immutable user tables atomically in the Hysteria, Hysteria2 and TUIC server
services. TUIC loads the UUID and password indexes together. The listener and existing
sessions keep their state during user updates.

Remove the `replace` directive when the pinned upstream version provides the same
synchronization. Run the live user-update regression against the replacement version before
removing the patch.
