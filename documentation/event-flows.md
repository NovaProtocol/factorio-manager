# Event flows

What the server-connector mod does for each event, in one place. Every handler is registered
in `control/events.lua` at load and never removed: a handler that registers or unregisters
while running would make a joining client's handler set differ from the server's.

Two rules sit above every chart:

- **A world change waits for an empty server.** Surfaces, platform copies, requests and
  conversions are refused while anybody is connected. Inventory writes are the exception:
  the game replicates those.
- **The manager decides, the node drives, the mod acts.** Game -> manager facts go over
  localhost UDP; manager -> game calls go over RCON. There is no stdin/stdout data path.

---

## 1. Boot: `on_init` and `on_configuration_changed`

`on_init` runs for a new save. `on_configuration_changed` also runs after a mod or settings
change. Neither creates platform copies; the manager's first RCON push does that, and only
while the server is empty.

```mermaid
flowchart TD
    A["on_init / on_configuration_changed"] --> B["state.ensure_storage()"]
    B --> C["log instance id"]
    C --> D{"configuration change?"}
    D -- yes --> E["storage.schema = SCHEMA"]
    D -- no --> F["convert.disable_crash_site()"]
    E --> F
    F --> G["convert.ensure_surfaces()<br/>owned surfaces only"]
    G --> H["restore_speed()<br/>game.speed = storage.speed"]
    H --> I["no mirror_platforms call<br/>copies wait for the manager"]
```

The platform copies are deliberately absent here: the boot/config handlers also run on a
client, and a client that removed its own copies desynced on the next rejoin. The manager's
`mirror_platforms` push is the only path that creates or repairs them.

---

## 2. Player events

### Join

```mermaid
flowchart TD
    J["on_player_joined_game"] --> J1["state.note('joined', player)"]
    J1 --> J2["server.apply_join_rule(player)"]
    J2 --> J3{"known identity and valid character?"}
    J3 -- no --> J4["return"]
    J3 -- yes --> J5["target = game.surfaces[instance()]<br/>or player.physical_surface"]
    J5 --> J6{"character.surface == target?"}
    J6 -- yes --> J7["leave the body alone"]
    J6 -- no --> J8["character.teleport(player.physical_position, target)"]
    J7 --> J9["map.refresh(player)"]
    J8 --> J9
```

The join rule touches the body only. It does not set the controller, the editor, the remote
view or the inventory; those belong to the client and changing them here is a world change
the client did not make.

### Leave

`on_player_left_game` is the safe window for surface work that arrived while somebody was
connected. It does **not** touch platforms.

```mermaid
flowchart TD
    L["on_player_left_game"] --> L1{"state.empty()?"}
    L1 -- no --> L2["return"]
    L1 -- yes --> L3{"storage.pending_surfaces?"}
    L3 -- no --> L4["return"]
    L3 -- yes --> L5["clear pending_surfaces<br/>convert.ensure_surfaces()"]
    L5 --> L6{"this instance declares custom forms?"}
    L6 -- yes --> L7["convert.create_custom_surfaces(own.forms)"]
    L6 -- no --> L8["map.refresh for connected players"]
    L7 --> L8
```

### Map button and deconstruction

```mermaid
flowchart TD
    G["on_gui_click"] --> G1["map.click(event)"]
    G1 --> G2{"element has a target instance,<br/>not this server, with an address?"}
    G2 -- no --> G3["return"]
    G2 -- yes --> G4["state.note('connect', player, target)"]
    G4 --> G5["player.connect_to_server(address)"]

    D["on_marked_for_deconstruction"] --> D1["platforms.cancel_copy_deconstruction(entity)"]
    D1 --> D2{"this is space,<br/>or not a platform surface?"}
    D2 -- yes --> D3["return"]
    D2 -- no --> D4["entity.cancel_deconstruction(force)<br/>protect_copy(platform)"]
```

A copy's hub and bays are `destructible=false`, `minable_flag=false` and `operable=false`;
cancelling the order is the backstop for an order placed before the flags were re-applied.

---

## 3. Connector platform events

One connector per planet, on both sides. A build or mine changes the bay layout; a slot change
is a request edit; a pod is a cargo delta; a hub going away is a deletion.

```mermaid
flowchart TD
    B["on_space_platform_built_entity"] --> B1{"connector platform?"}
    B1 -- no --> B2["return; ensure_all handles a native duplicate"]
    B1 -- yes --> B3{"hub or cargo bay?"}
    B3 -- yes --> B4["mark dirty; push connector_state (bays, layout, weight)"]
    B3 -- no --> B5["queue a mine; refund the item next tick"]

    M["on_space_platform_mined_entity"] --> M1{"hub?"}
    M1 -- yes --> M2["push connector_deleted"]
    M1 -- no --> M3["mark dirty; push connector_state"]

    S["on_entity_logistic_slot_changed"] --> S1{"pad or connector hub?"}
    S1 -- no --> S2["silo log or ignore"]
    S1 -- yes --> S3["re-assert Incoming/Outgoing sources"]
    S3 --> S4["enforce the pad: only Incoming"]
    S4 --> S5["push connector_state (no cargo, plus weight)"]
```

The push is one `connector_state` per connector per tick: several slot events in one GUI action
are coalesced by `connector.tick`, and the mod's own filter writes are ignored through a write
counter so enforcement cannot re-enter itself.

### Deleting a connector

`on_space_platform_mined_entity`, `on_pre_player_mined_item`, `on_entity_died` and a
`scheduled_for_deletion` state change are all bound. The first one that sees the hub pushes
`connector_deleted`; a five-second dedupe keeps one deletion from being reported four times.
The manager deletes the counterpart and both sides are rebuilt hub-only.

---

## 4. Timed work: `on_nth_tick`

The connector removed every platform timer. What remains is work that is not a platform
mirror. The connector queue runs every tick, but it does nothing unless an edit, a build, a
refund or a connector retry is waiting; it is a dispatch, not a poll of the game.

```mermaid
flowchart TD
    T1["on_nth_tick(1) — dispatch"] --> C1{"anything queued?"}
    C1 -- no --> C2["return"]
    C1 -- yes --> C3["connector.tick<br/>push coalesced state, refund strays, retry creates"]

    T60["on_nth_tick(60) — 1 s"] --> A1["asteroid sweep (planet)"]
    T60 --> A2["surface check"]
    T60 --> A3["map refresh"]
    T60 --> A4["research, only when it moved"]

    T3600["on_nth_tick(3600) — 1 min"] --> K1["foreign chunk sweep"]
    T600["on_nth_tick(600) — 10 min"] --> P1["pod queue re-send"]
```

| cadence | path | data | cost control |
|---|---|---|---|
| 1 tick | connector queue | coalesced state, refunded strays, create retries | empty in the common case |
| 1 s | asteroid sweep, surface check | planet copies only | cheap no-op |
| 1 s | map, research | server buttons; research only when it moved | |
| 1 min | foreign chunks | surfaces this server does not own | |
| 10 min | pod queue | re-send pod events for 60 s | durable queue |

The one sweep that is not a tick handler is the manager's startup reconcile: pause the fleet,
read both sides of every connector, apply the canonical state, verify the weights, resume.

Every scheduled call is wrapped in `guard`; a failure is a log line, not a server exit.

---

## 5. Research events

All six routes lead to the same record + push. The manager applies the shared technology to
the fleet.

```mermaid
flowchart TD
    R1["on_research_started"] --> N["research.note_research(kind, tech)"]
    R2["on_research_finished"] --> N
    R3["on_research_cancelled"] --> N
    R4["on_research_reversed"] --> N
    R5["on_research_queued"] --> N
    R6["on_research_moved"] --> N
    N --> Q["state.record_event()<br/>durable queue"]
    N --> U["outbound.push('research_event')<br/>event, tech, queue"]
    U --> M["manager applies the shared tech"]
```

`on_research_finished` also reports the technology the game moved on to, if anything was
queued behind it.

---

## 6. Inbound RCON: manager/node -> game

The manager never opens RCON itself; the node does. The mod's remote interface and the
`-call` console command are the same entry point.

```mermaid
sequenceDiagram
    participant M as Manager
    participant N as Node
    participant G as Game (mod)

    M->>N: POST /platforms/mirror (or another node API)
    N->>G: RCON server-connector-mod-call
    G->>G: remote.call(MOD, fn, args)
    G-->>N: JSON result via rcon.print
    N-->>M: JSON response
```

The calls that change a world check `state.empty()` themselves:

| call | gate | effect |
|---|---|---|
| `set_instance` | nobody connected if the id changes | store identity; `convert.ensure_surfaces()`; `connector.ensure_all()` |
| `set_topology` | surface changes deferred if connected | store destinations; `pending_surfaces` picks surfaces up on leave; `connector.ensure_all()` |
| `set_body_location` | no world change | store the body fact; the join rule applies it |
| `connector_ensure` | known identity | make the connector(s) if missing; enforce the groups and the pad |
| `connector_state` | none | read one connector: groups, pads, cargo, bays, layout, weight, clock |
| `connector_apply` | none | write the canonical state (groups, pad, cargo, bays); return the weight |
| `connector_delete` | manager only | remove the connector so both sides can be rebuilt |
| `mirror_platforms` | retired | returns `skipped`; the whole-list mirror is gone |
| `apply_cargo_delta`, `apply_requests` | inventory writes | the older per-item helper path; `connector_apply` is the mirror's |
| `create_surfaces`, `delete_surface`, `settle` | empty (or refused) | custom surface work |
| `set_paused`, `set_speed` | none | `game.tick_paused`, `game.speed`; `set_paused` is the startup reconcile |

---

## 7. Event registry at a glance

| event | handler | gate | result |
|---|---|---|---|
| `on_init` | boot | — | storage, crash site, surfaces, speed; connector ensured if known |
| `on_configuration_changed` | boot | — | schema + the same boot work |
| `on_player_joined_game` | join | known identity | body moved to this server's surface; map refreshed |
| `on_player_left_game` | leave | empty | deferred surfaces created |
| `on_gui_click` | map button | target has an address | record connect; `connect_to_server` |
| `on_space_platform_built_entity` | connector guard | connector platform | hub/bay: push state; anything else: mine and refund |
| `on_space_platform_mined_entity` | connector guard | connector platform | hub: push deleted; bay: push state |
| `on_entity_logistic_slot_changed` | request edit | pad or connector hub | enforce sources and the pad; push state |
| `on_space_platform_changed_state` | connector state | connector platform | push state; a scheduled deletion pushes deleted |
| `on_pre_player_mined_item`, `on_entity_died` | connector deletion | hub | push deleted (deduped) |
| `on_nth_tick(1)` | connector dispatch | known | coalesced pushes, refunds, create retries |
| `on_nth_tick(60)` | sweep, surface, map, research | known | 1 s work |
| `on_nth_tick(3600)` | foreign chunks | known | 1 min |
| `on_nth_tick(600)` | pod queue | known | re-send for 60 s |
| `on_research_*` | research | — | record + UDP event |

The map/console diagnostics: `server-connector-connector` reports the connector, its two
groups, the pad, the weight and the last events; `-platforms` reports each platform's bay
count, layout hash, asteroid count and other-entity count; `-status` reports this server's
identity and players.
