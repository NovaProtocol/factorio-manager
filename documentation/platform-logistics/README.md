# Platform logistics

The fleet runs one save per server. The real space platforms live on the `space` server;
every planet keeps a copy — a hub and the same number of cargo bays as the real platform, no
asteroids and nothing that can damage it — so its players can see the platforms, request from
them and launch to them.

Copies are made, kept, repaired and pruned only by `mirror_platforms`, from the manager's
RCON list and only while the server is empty. Boot, configuration-change and leave handlers do
not touch platforms: those run on a client as well, a client that applied them removed its own
copies, and the game desynced on the next rejoin. Names are not unique — the fleet has several
`[item=calcite]` platforms — so both the copy builder and the manager pair platforms by name
and then by index order, never by name alone.

The manager sends each real ship's cargo-bay offsets from its hub. A copy's bays are placed at
those offsets, so a copy is the same hub-and-bay shape rather than a ring. On every empty-server
push the copy is compared with the ship: a missing hub is rebuilt; a wrong bay count or layout
is repaired in place; any entity other than the hub or a bay is removed; asteroid chunks are
destroyed. The mirror log reports `layout mismatch(es)`, `with other entities`, `with asteroids`
and `unprotected` for exactly this check. A build or mine on the real platform emits a
`platform_layout` event, which makes the manager push the new list at once instead of waiting
for the next poll.

The copies are read-only for players: `destructible=false`, `minable_flag=false` and
`operable=false` on the hub and every bay; a deconstruction order on a copy is cancelled. A
cargo or request write is refused if the copy's bay count no longer matches the real ship, and
an insert/remove counts only what actually moved, so a reduced copy cannot silently stop at a
smaller cap. A copy that has to go is unprotected before `destroy(1)` — a protected platform
survives `destroy(0)` even though the call succeeds.

The bay layout is carried by the 10 Hz UDP meta, not the RCON platform list: a full layout in
the list made the space server's reply too large to decode.

Cargo moves in two directions, and they are not the same shape:

| Direction | Where it happens | How it is carried |
|---|---|---|
| Planet ↔ platform | Between two saves: the pod is in the planet's save, the hub in space's | Pod events + RCON mirror, per item/quality/count |
| Platform ↔ platform | Inside the space server, by the game's own platform logistics | No pod event crosses a save; the periodic audit catches it |

## Lua does the bare minimum

The mod exposes helpers; the manager owns every decision. They are registered with the RCON
interface (`server-connector-call {"fn": ...}`) and called by the scheduler with the same
functions.

| Helper | Cost | What it does |
|---|---|---|
| `platform_meta()` | cheap | Index, name, state, location, connection, distance, paused, hub unit, bay count, request hash. No inventory. |
| `platform_hub_dump{index, cursor, limit}` | heavy, paged | Hub cargo (`item`, `quality`, `count`) and requests. One page per call; `done` says when it ends. |
| `platform_cargo{index}` / `platform_requests{index}` | heavy | The unpaged read, for a manual RCON call. |
| `platform_audit()` | heavy | Raw item totals summed across every platform on this server. Platform identity is deliberately absent. |
| `apply_cargo_delta{platform, ordinal, ops}` | write | Inserts positive counts, removes negative ones. `ordinal` picks one of several platforms with the same name, in index order. Inventory writes are replicated by the game, so this is the live-safe mutation. |
| `apply_requests{platform, ordinal, requests}` | write | Replaces a copy's logistics filters, selected the same way. Refused while anybody is connected: an RCON-driven world change is not replicated to a client. |

The cheap `platform_meta` (identity, position, state) runs every 30 ticks (2 Hz, all
servers). The full `platform_meta` — bay count, layout, copy checks and request hash — runs
every 5 s; a build/mine event carries a new layout at once. The hub dump runs every 30 s and
only when its cargo hash changed; the aggregate audit every five minutes. A whole hub is
never sent in one datagram: pages carry `platform`, `cursor`, `next`, `total`, `hash`,
`done`.

The heavy walks were deliberately taken off the 10 Hz path after the space server fell to
17 UPS: walking every bay and every entity ten times a second was the mod's largest
constant cost. `/server-connector-mod-streams off` on one server stops its platform UDP
streams for a baseline measurement; `on` restores them. Slow calls log their cost
(`slow cheap meta`, `slow full meta`, `slow hub dump`, `slow audit`).

## The manager owns the math

`manager/src/api/platforms.go` stores every push and persists it to
`<state-dir>/platforms.json`, so the interface still shows the fleet after a manager restart.

- **Meta** is a whole list from each server. Each push rebuilds that instance's map, so a
  platform that is gone is pruned; duplicates are kept by name and index.
- **Hub pages** are reassembled by `instance|platform|hash`; an unfinished dump is dropped
  after 30 s and the next push (or a resync) sends it again.
- **Audit**: each planet's raw totals are compared with space's. The difference is logged and
  exposed at `/api/fleet/platforms/audit`; it names the stacks that are missing or over.
  It is what catches a platform-to-platform transfer, a missed pod event and a duplicate
  apply. Repair only happens at boot/empty.
- **Resync** (`POST /api/fleet/platforms/resync`, admin) pulls a fresh meta and every hub page
  from each server over RCON through the node, pairs space and copy entries by name and then
  index order (names repeat), computes the per-platform difference against space, and sends
  each planet only that difference (`apply_cargo_delta`) plus the current requests
  (`apply_requests`) with the same ordinal. The real space platforms are never written to.
- Every push carries `origin`, `origin_epoch`, `seq` and `kind`. An epoch change means the
  save restarted, so the store is cleared and the next picture is trusted as new.

## Interface

- Manager: `/platforms` — per-server platform list, cargo, requests, audit drift, freshness,
  and the resync button. JSON at `/api/fleet/platforms/detail`,
  `/api/fleet/platforms/audit`, `/api/fleet/platforms/sync-status`.
- The existing `/api/fleet/platforms` still proxies the space server's live list; it is what
  the current React pages read.

## Failure modes

| What happened | What heals it |
|---|---|
| A UDP datagram dropped | The next 10 s hash-driven dump, or a resync; an unfinished assembly is discarded after 30 s |
| A duplicate datagram | The store replaces by the same assembly key; the diff is idempotent |
| A save restarted | `origin_epoch` changes; the store clears that instance |
| A platform↔platform move on space | No pod event; the aggregate audit reports it, and a resync sends the per-platform difference to the copies |
| A pod destroyed in flight | The source was already decremented by the game; nothing is credited. The snapshot expires and is logged |
| A copy edited by a player | The hub and bays are minable=false/operable=false and deconstruction is cancelled; a cargo write to a copy whose bay count differs is refused. The next empty-server push repairs any remaining difference; space still wins the cargo and requests |
| A hub deleted on space | Its copy is recreated by the mirror at boot/empty; the next meta push prunes the old row |
| A node unreachable during resync | That server is reported in `pulled` and the rest still apply |
