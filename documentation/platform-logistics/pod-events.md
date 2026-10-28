# Pod events: planet ↔ connector cargo

## The model

Every planet has one connector platform. A cargo pod that moves items to or from that hub is a
delta between the planet save and the space save:

- `on_cargo_pod_started_ascending` / `on_cargo_pod_finished_ascending` — a pod has left a
  connector hub → remove the same cargo from the counterpart.
- `on_cargo_pod_delivered_cargo` — a pod has arrived at a connector hub → add it to the
  counterpart.

The event fires in the save that owns the pod. The manager is the only wire between the two
saves; the event is a trigger, not a cross-server message.

## What the events actually mean

| event | fires on | means |
|---|---|---|
| `on_cargo_pod_delivered_cargo` | the destination surface | the pod finished delivering; `spawned_container` is the container for a surface destination |
| `on_cargo_pod_started_ascending` | a space platform hub, or another non-rocket launch | the pod has just left the platform |
| `on_cargo_pod_finished_ascending` | any surface, including a planet | the pod has left that surface; `launched_by_rocket` says whether a rocket did it |
| `on_cargo_pod_finished_descending` | the destination surface | the pod landed, at a station or on the ground |

Register one arrival trigger, not both: `delivered_cargo` is the fleet's (the pod is empty by
then, so the cargo is read from the launch-side record); `finished_descending` fires earlier
and doubles it if also applied. The event does not carry an item list — read the pod's
inventory inside the handler, and drop the event if the entity is already invalid rather than
guessing a delta.

## The flow

1. The handler reads the pod's cargo (item, quality, count) and writes a durable record to
   `storage.pod_queue` **before** sending anything:
   `{id, direction, planet, role, name, cargo, weight}`.
2. The record is pushed over UDP as `connector_pod`. The id is
   `planet:pod_unit_number:direction:instance`; the manager de-duplicates for an hour, so a
   retry is harmless.
3. The manager applies the delta to the counterpart's connector through
   `connector_apply {planet, ops}`. The origin hub has already changed in its own game; nothing
   is written back to it.
4. The reply carries the counterpart's hub weight. A weight that does not match the event's
   weight triggers a resync of that one connector.
5. The queue is re-sent for 60 seconds. A crash or a dropped datagram replays it.
6. A record is removed on the timer, not on an ack: an RCON ack would write the origin's
   storage while a player is connected, which is a client-side divergence.

## Request edits are not pod events

`on_entity_logistic_slot_changed` is the request trigger. The mod re-asserts the two groups
and their sources, then pushes `connector_state`. A request edit deliberately carries **no
cargo**, so it cannot undo a pod that landed between the read and the apply. The weight still
travels with it.

## Why not a tick loop

A tick loop that also carries cargo is the wrong shape: it is a full read of every hub to
discover something a pod event already says, and it cannot tell a player moving items from a
pod arrival. The connector does not poll: the pod queue is the fast path, and the startup
reconcile is the only sweep.

## Tests

- A planet-to-connector pod adds on the counterpart; a connector-to-planet pod removes.
- A pod destroyed in flight credits nothing; the launch direction still removes, and the
  startup reconcile reports the loss.
- A dropped datagram replays from `storage` once; a duplicate id is ignored.
- A request edit racing a pod delta: the request carries no cargo, so the delta survives.
- A connector deleted while a pod is in flight: both sides rebuild hub-only and the arriving
  delta is applied to the new hub or logged by the weight check.

## Research

Research is not a pod. It keeps its own sync path; the connector work does not touch it.
