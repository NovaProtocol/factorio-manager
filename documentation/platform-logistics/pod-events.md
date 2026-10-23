# Pod events: planet ↔ platform cargo

## The proposal

On a planet server, signal the space server when a cargo pod moves cargo:

- `on_cargo_pod_delivered_cargo` — cargo has arrived at a platform copy → tell the manager
  to add it to the real hub on the space server.
- `on_cargo_pod_started_ascending` — cargo has left a platform copy → tell the manager to
  remove it from the real hub on the space server.

This is the right direction. The planet server owns the copy a player interacts with, so
both events happen in the planet's save, where the real hub is not. The space server has no
pod to react to, and the two saves share no inventory. A signal per pod is the only way the
real hub can learn what the copy did.

## What the events actually mean

The runtime docs are specific:

| event | fires on | means |
|---|---|---|
| `on_cargo_pod_delivered_cargo` | the destination surface | the pod finished delivering; `spawned_container` is the container for a surface destination |
| `on_cargo_pod_started_ascending` | a space platform hub, or another non-rocket launch | the pod has just left the platform |
| `on_cargo_pod_finished_ascending` | any surface, including a planet | the pod has left that surface; `launched_by_rocket` says whether a rocket did it |
| `on_cargo_pod_finished_descending` | the destination surface | the pod landed, at a station or on the ground |

So the pair above covers the copy-platform directions:

- **platform copy → planet**: `started_ascending` on the planet's copy → remove from space.
- **planet → platform copy**: the pod lands on the copy → `delivered_cargo` on the planet →
  add to space.

`finished_ascending` is not the platform-to-planet signal; it is the planet-to-space
departure (and includes rockets). Register it as a fallback/observability event, not as the
primary remove signal. `finished_descending` is a useful cross-check against
`delivered_cargo`; do not apply from both or the same cargo is counted twice.

The event does **not** carry an item list. Read the pod's inventory, or `spawned_container`
for a surface delivery, inside the handler. If the entity is already invalid, drop the event
and let the audit heal it; do not guess a delta.

## The flow

1. The handler runs on the planet server and reads the pod's cargo: item, quality, count.
2. It writes a record to a durable queue in `storage` **before** sending anything:
   `{tick, pod_unit_number, direction, platform, ordinal, cargo}`.
   The queue is the source of truth; a UDP datagram is only a notification.
3. The queue is drained over UDP to the manager. Each record has a stable id
   (`instance:pod_unit_number:tick:direction`) so a retry is ignored.
4. The manager applies the delta to the real space hub through the node's RCON
   `apply_cargo_delta`, with the platform's **ordinal** when names repeat. The copy's own hub
   already changed in the game that raised the event; nothing is written back to it.
5. A record is removed from the queue only after the manager acknowledges the apply. A
   crash or a dropped datagram replays it; the id makes the replay harmless.
6. Every 60 s the audit compares the copy's totals with space's. Drift is logged and fixed
   at the next empty window by the existing resync. The pod queue is the fast path; the
   audit is the backstop.

Inventory writes are the one mutation the game replicates to clients, so applying a cargo
delta to the real hub is live-safe. **Request** writes are not: `apply_requests` refuses
while anybody is connected. A request poll can run on a timer, but it must queue and apply
only when the server is empty.

## Why not per-tick

A per-tick loop that also carries cargo is the wrong shape:

- A copy's hub is a real inventory. Comparing it with space every tick is a full read of
  every platform, every tick, on every planet, to discover something a pod event already
  says.
- Requests cannot be written while a player is connected, so a per-tick request sync would
  be refused most of the time and would have to keep the desired state anyway.
- The tick loop cannot tell a player moving items in the copy's hub from a pod arrival; the
  pod event can.

Use the tick loop for **reconciliation only**: a low-rate request poll, the audit, and the
next empty-window resync. Use the pod events for the cargo that actually moves.

## Copies at boot and the space map

The copies are the manager's, not the mod's, decision. `mirror_platforms` makes, keeps and
prunes them from the manager's RCON list, only when the server is empty. It creates the hub
and the same number of cargo bays as the real platform, no asteroids, and protects them.
The `on_init` / `on_configuration_changed` / `on_player_left_game` handlers must not call it:
they run on a client too, and a client that removes its own copies desyncs on the next
rejoin.

An empty list is not an order to delete everything; only a real list prunes. At boot, with
no players connected, the manager's push creates the copies. Showing the space map is then
the client's normal platform view of those copies; there is no second, fabricated map to
show.

## Names are not unique

`LOL`, `DANGEROUS SUBSTANCE` and several `[item=calcite]` platforms repeat. Every layer keys
by name **and** index order:

- the copy builder pairs the nth real platform with the nth copy of that name;
- the manager stores by name and index, and pairs by name and order;
- `apply_cargo_delta` / `apply_requests` carry the ordinal, and `find_platform` selects the
  nth platform of that name by index.

Keying by name alone gave 12 copies of 16 platforms and could put cargo on the wrong
duplicate.

## Research

Research is not a pod. It already has its own sync path and should not be folded into this
queue. The platform work must not change how research events are applied.

## Tests before this ships

- A planet-to-copy pod raises `delivered_cargo` on the planet, and a copy-to-planet pod
  raises `started_ascending`; log the pod's inventory at the event.
- A pod destroyed in flight produces no add; the launch direction still removes from the
  real hub, and the audit reports the loss.
- A dropped datagram replays from `storage` once; a duplicate id is ignored.
- Two platforms with the same name move cargo in the same tick and land on the right copies.
- A request changed on a copy while a player is connected is applied at the next empty
  window, not refused into a lost update.
- A client joins, leaves and rejoins a planet while a mirror push is pending: no desync.
