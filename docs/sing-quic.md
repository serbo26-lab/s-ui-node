# sing-quic dependency

The local module in `third_party/sing-quic` is based on
[`6fa4bb84d0bd`](https://github.com/SagerNet/sing-quic/commit/6fa4bb84d0bd).
It publishes immutable user tables atomically in the Hysteria, Hysteria2 and
TUIC server services. TUIC loads the UUID and password indexes together.
The listener and existing sessions keep their state during user updates.

Remove the `replace` directive and the local module when the pinned upstream
version provides the same synchronization. Run the live user-update regression
against the replacement version before removing the patch.
