# sing-quic dependency

[English](sing-quic.md) | [Русский](sing-quic.ru.md)

The replacement in `go.mod` pins the patched module from the [`deps/sing-quic-auth`
branch](https://github.com/serbo26-lab/s-ui-node/tree/deps/sing-quic-auth/third_party/sing-quic).
It is based on [`6fa4bb84d0bd`](https://github.com/SagerNet/sing-quic/commit/6fa4bb84d0bd)
and publishes immutable user tables atomically in the Hysteria, Hysteria2 and TUIC server
services. TUIC loads the UUID and password indexes together. The listener and existing
sessions keep their state during user updates.

Remove the `replace` directive when the pinned upstream version provides the same
synchronization. Run the live user-update regression against the replacement version before
removing the patch.
