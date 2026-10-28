# Platform logistics

The fleet runs one save per server. There is **one connector platform per planet**, not a copy
of every fleet platform:

| where | name |
|---|---|
| the planet's save | `Space Platforms` |
| the space save | `[planet=<id>] <Planet> Hub` |

Both are real and both are writable. An edit on either side is pushed over UDP, the manager
applies the same change to the counterpart over RCON, and the counterpart's hub weight is the
receipt: a weight that does not match means the mirror missed something, and the manager
re-reads that one connector.

## What may exist

Only the platform hub and cargo bays. Anything else a player builds on a connector is mined
away — the item comes back to the player, or is refunded to the hub when nobody is connected —
so nothing is destroyed with its contents. `destructible = false` makes the hub and bays
immune to asteroids; `minable_flag` and `operable` stay true so a player can remove a bay
(mirrored) or delete the platform (both sides are removed and a fresh hub-only platform is
made).

## Requests and their sources

In 2.1 a logistic filter carries its source: `request_from` is `planet`, `platforms` or
`all`, and `import_from` names one space location. The fleet forbids `all` and forces one
source per group:

| group, planet side | group, space side | source |
|---|---|---|
| `Incoming (Space to Planet)` | `[space-location=solar-system-edge] Space to [planet=<id>] <Planet>` | `request_from = "platforms"` |
| `Outgoing (Planet to Space)` | `[planet=<id>] <Planet> to [space-location=solar-system-edge] Space` | `request_from = "planet"`, `import_from = <planet>` |

The landing pad carries exactly the `Incoming (Space to Planet)` group and no other; it is
re-created when removed. `max` is always `nil` (infinite) on every filter the mod writes: a
finite maximum is what makes a hub offload the excess to the planet below, and on the space
server the planet below is a stale surface with a landing pad.

## The flow

1. A player edits a request on a hub or the landing pad. `on_entity_logistic_slot_changed`
   fires; the mod re-asserts the two groups and their sources, then pushes the whole
   connector state with its Lamport clock and hub weight.
2. The manager stores it, applies it to the counterpart, and compares the weights. A
   mismatch triggers a targeted resync of that one connector.
3. A pod leaving or arriving at a connector hub is a delta applied to the counterpart. The
   event carries the planet, the side, the cargo and the hub weight.
4. At fleet start the manager pauses the fleet, reads both sides of every connector, applies
   the canonical state (higher clock wins; equal clock, the planet side), verifies the
   weights, then resumes.

There is no platform polling. The one sweep is the startup reconcile. Group shape is
enforced convergently: a deleted or renamed group is corrected on the next slot event and at
boot.

## Failure modes

| What happened | What heals it |
|---|---|
| A UDP datagram dropped | The next edit; the startup reconcile |
| A request edit while a pod landed | Request edits carry no cargo, so the pod delta is not undone |
| A source field the game refuses | The write falls back to the shape the game accepts, and the log says so |
| A duplicate platform | `ensure_all` removes anything that is not the connector |
| A connector deleted | The manager deletes the counterpart and both sides are rebuilt hub-only |
| The two weights differ | That planet is resynced on its own |
