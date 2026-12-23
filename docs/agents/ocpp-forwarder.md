# OCPP Forwarder Architecture

The OCPP forwarder (`charger/ocpp/forwarder.go`) is a hybrid proxy that lets a charger talk to evcc and external OCPP services at the same time. Chargers connect directly to evcc's central system on the normal port. Each `ForwarderRule` connects one service to a station. A service above reporting gets a "sidecar" WebSocket connection to its upstream server that is kept for the lifetime of the charger connection. Services that only report get a read-only copy of the charger's messages (see below).

The forwarder is opt-in: hooks (`chargerConnectHook`, `chargerDisconnectHook`, `chargerMessageHook` in `instance.go`) do nothing unless a rule matches, so a charger without a rule behaves exactly as before.

## Services and modes

A station has a flat list of services: rules sharing a `stationId` (or `*` for all chargers without rules of their own). Each rule has a `mode`:

| `mode`      | The service may           | Behaviour                                                                  |
| ----------- | ------------------------- | -------------------------------------------------------------------------- |
| `report`    | receive all charging data | read-only copy of every Call, evcc answers the charger itself              |
| `authorize` | also approve charges      | answers `Authorize`, `StartTransaction`, `StopTransaction`, `DataTransfer` |
| `control`   | also send commands        | like `authorize`, and its Calls are injected into the charger              |

- Rules stored before modes existed are migrated when decoded: the former `readOnly` flag becomes `authorize`, its absence `control`. The rules are written back at boot, `readOnly` is never stored again. An unknown mode counts as `report`, the least access.
- At most one service per station goes beyond `report`. It is the main upstream. Only `report` services is valid: evcc then answers the charger itself, as without any rule.
- No two services of a station may reach the same upstream station (URL plus station id, an omitted station id being the charger's own). A second connection under one identity would displace the first. The HTTP handler rejects such lists (`validateForwarderRules`); at runtime the first rule wins and the others are left out (`services`).
- Rules without a URL are ignored.
- The status is flat: one `ForwarderSessionStatus` per charger and service, carrying its mode.

## Message handling

For the main upstream, two kinds of handling apply at the same time, selected per message by its action.

### Transparent relay (billing-critical)

For the actions in `actionsRelayedToUpstream` (`Authorize`, `StartTransaction`, `StopTransaction`, `DataTransfer`), upstream is the authoritative Central System:

1. Charger sends the Call to evcc.
2. The message hook forwards it to the upstream sidecar and bypasses evcc's OCPP handler.
3. Upstream's `CallResult`/`CallError` is relayed back to the charger.

evcc's handler is never invoked for these. This lets the pay backend control authorization, issue its own transaction IDs, and see consistent Start/Stop pairs.

evcc still observes the outcome: when upstream accepts a `StartTransaction`, the charger's `idTag` and upstream's `transactionId` are recorded on the connector (`trackTransaction`), and `StopTransaction` clears them. This keeps RFID-based vehicle identification working without evcc answering or influencing authorization.

### Sidecar observation (informational)

For all other messages (`BootNotification`, `StatusNotification`, `MeterValues`, `Heartbeat`, etc.):

1. Charger sends the Call to evcc, which processes it normally.
2. The same frame is also mirrored to the upstream sidecar.

Upstream observes the session while evcc manages the charger as usual.

## Upstream to charger (commands)

Calls (type 2) initiated by upstream are injected into the charger via `CS.Write`, but only in mode `control`. The charger's `CallResult`/`CallError` is routed back to upstream. Examples: `RemoteStartTransaction`, `RemoteStopTransaction`, `GetConfiguration`, `ChangeConfiguration`, `TriggerMessage`, `SetChargingProfile`.

`ChangeConfiguration` for `MeterValueSampleInterval` is intercepted: the forwarder absorbs it as a local throttle on `MeterValues` forwarded to upstream and replies `Accepted` without touching the charger's own config. evcc still processes every `MeterValues` frame for energy management.

## Mode authorize

In mode `authorize` the upstream answers authorization and transactions but cannot control the charger. Any incoming Call from upstream is answered with a `SecurityError` and not forwarded. The mode is resolved per message, so changing it between `authorize` and `control` does not require reconnecting the sidecar.

## Reporting services (mode report)

Services in mode `report` (`forwarder_mirror.go`) are meant for reporting or monitoring, for example a third party that must see the charger's data while another backoffice does the billing. Unlike the main upstream, they only watch:

- Every Call of the charger is copied to them. Nothing is relayed, so their replies never reach the charger and evcc's handler is never bypassed because of them.
- Calls from their upstream are answered with a `SecurityError` CallError. Results and errors from it are discarded.
- On (re)connect a service first receives the cached `BootNotification` and the last `StatusNotification` per connector, with fresh message ids.
- Frames wait in a bounded backlog (oldest dropped first) while the service is offline and are delivered in order after it reconnects.
- After a reconnect the replayed boot and last status come before the backlog, so a newer status can precede older frames such as `StartTransaction` and `StopTransaction`. The backlog holds 1000 frames, so a long outage can drop transactions without notice. That is acceptable for reporting: it is not a delivery guarantee.
- They are dialled with backoff for as long as the charger is connected, are keyed by the upstream station they reach, and are redialled when their connection parameters change. As for the main upstream, the backoff only resets after a session that lasted, so an upstream that accepts and drops at once is not dialled in a tight loop.
- A rule that changes its mode is stopped as a reporting service before it is started as the main upstream or the other way round. The rules are resolved and the sessions are installed under the locks that guard the charger's connection state, so reconciliations cannot overwrite each other and a charger that just disconnected gets none.
- Queued `BootNotification` and `StatusNotification` frames that the replay snapshot already covers are dropped, so a reconnect does not repeat or reorder state.
- Once an hour, each service logs what was written to its upstream (messages, meter values, reported energy, disconnects) to compare with that side. Nothing is persisted.

## Connection lifecycle

Frames that arrive from a charger before its sidecar finishes dialling are buffered (`pendingMsgs`) and flushed in order once the sidecar connects, so early messages such as `BootNotification` still reach upstream. If the dial fails or upstream drops mid-session, any buffered or in-flight relay Calls are answered to the charger with a `CallError` so it is not left hanging, and the failure is surfaced to the UI via `forwarderErrors`.

When the upstream connection fails while the charger stays connected, the sidecar is re-dialled automatically with exponential backoff (`runUpstreamSidecar`, 5s up to 5min; only a session lasting at least a minute resets the backoff, so an upstream that accepts and drops at once is not hammered). Between attempts the relay actions fall back to evcc's local handler, so charging continues but upstream misses those transactions. The reconnect loop ends when the charger disconnects, the rule is removed, its connection parameters change (`ApplyForwarderRules` dials its own sidecar in that case), or a newer loop for the same charger takes over. A loop that lost its reason to run exits after its current backoff wait. Only the charger's current loop may install a sidecar, so a dial still in flight for an outdated rule is discarded.

The last `BootNotification` of each connected charger is cached (`lastBoot`). When a sidecar connects mid-session (after an upstream reconnect or a rule added at runtime) and the pending buffer does not already carry a boot frame, the cached frame is replayed to upstream with a fresh message id, since many backends expect a boot before accepting transactions. Upstream's reply to the replay is discarded; evcc answered the charger's original boot long ago.

Rules can be changed at runtime through `ApplyForwarderRules`. Sidecars for removed rules are closed, rules with changed connection parameters are re-dialled, and rules for chargers that are not connected are test-dialled to surface unreachable hosts immediately.
