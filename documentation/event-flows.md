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

## 3. Space platform events and the copy round trip

### A building placed or removed on a real platform

```mermaid
flowchart TD
    B["on_space_platform_built_entity"] --> A["announce_platform_layout"]
    M["on_space_platform_mined_entity"] --> A
    A --> A1{"instance == space?"}
    A1 -- no --> A2["return"]
    A1 -- yes --> A3["platform = event.platform<br/>or entity.surface.platform"]
    A3 --> A4["outbound.push('platform_layout')<br/>name, index, bays, layout, layout_hash"]
    A4 --> A5["manager: update the stored layout<br/>and pushPlatforms()"]
    A5 --> A6["every hosted node:<br/>POST /platforms/mirror"]
    A6 --> A7["node: RCON server-connector-mod-call<br/>calls mirror_platforms(entries)"]
    A7 --> A8{"known, empty, planet?"}
    A8 -- no --> A9["skip: no identity / somebody connected /<br/>space / custom instance"]
    A8 -- yes --> A10["group by name<br/>prune copies beyond the wanted count"]
    A10 --> A11{"copy exists<br/>and has a hub?"}
    A11 -- yes --> A12["keep: set position/paused,<br/>place bays at real offsets,<br/>remove other entities,<br/>destroy asteroids, protect"]
    A11 -- no --> A13["destroy a broken copy, then<br/>create_space_platform + apply_starter_pack,<br/>bays, strip others, protect"]
    A12 --> A14["log copy count, layout mismatches,<br/>other entities, asteroids, unprotected"]
    A13 --> A14
```

The copy is applied at the planet's next empty window. A build while somebody is on that
planet is remembered by the manager and retried; it is not applied live, because that would
desync the connected client.

### A real platform changes state

```mermaid
flowchart TD
    S["on_space_platform_changed_state"] --> S1{"platform valid?"}
    S1 -- no --> S2["return"]
    S1 -- yes --> S3["outbound.push('platform')<br/>state, location, connection, distance"]
    S3 --> S4["manager platform store"]
```

---

## 4. Timed work: `on_nth_tick`

The cadence is deliberate: the cheap facts are frequent, the full walks and cargo reads are
slow. The space server was at 17 UPS when the full bay/entity walks ran at 10 Hz.

```mermaid
flowchart TD
    T30["on_nth_tick(30) — 2 Hz"] --> P1["tick_positions<br/>space only -> 'platform_positions'"]
    T30 --> P2["tick_meta<br/>all servers -> cheap 'platform_meta'"]

    T60["on_nth_tick(60) — 1 s"] --> K{"state.known()?"}
    K -- no --> K1["return"]
    K -- yes --> S1["sweep_asteroids<br/>planet kind only: destroy asteroid chunks"]
    K -- yes --> S2["map.tick<br/>refresh the server buttons"]
    K -- yes --> S3["tick_research<br/>only when progress moved -> 'research'"]
    K -- yes --> F{"game.tick % 300 == 0?"}
    F -- yes --> F1["tick_meta_full<br/>bays, layout, request hash<br/>asteroids/other on planets only"]

    T1800["on_nth_tick(1800) — 30 s"] --> H1["tick_hub<br/>dump changed hubs -> 'platform_hub_dump'"]
    T18000["on_nth_tick(18000) — 5 min"] --> A1["tick_audit<br/>item totals to platform_audit"]
```

| cadence | path | data | cost control |
|---|---|---|---|
| 2 Hz | positions + cheap meta | identity, position, state, hub | no inventory, no entity walks |
| 1 s | research | technology, progress, delta, queue | only when it moved |
| 1 s | asteroid sweep | planet copies | `destroy_asteroid_chunks` per planet platform |
| 5 s | full meta | bays, layout, request hash, copy checks | no space "other" walk; event carries new layouts |
| 30 s | hub dump | cargo and requests, paged | only when the hub hash changed |
| 5 min | audit | raw totals, paged | safety net, not a live feed |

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
| `set_instance` | nobody connected if the id changes | store identity; `convert.ensure_surfaces()` |
| `set_topology` | surface changes deferred if connected | store destinations; `pending_surfaces` picks surfaces up on leave |
| `set_body_location` | no world change | store the body fact; the join rule applies it |
| `mirror_platforms` | empty, planet only | create/repair/prune copies |
| `apply_cargo_delta` | inventory write; copy must have the ship's bay count | insert/remove only what actually moved |
| `apply_requests` | empty | replace the copy's request filters |
| `create_surfaces`, `delete_surface`, `settle` | empty (or refused) | custom surface work |
| `set_paused`, `set_speed` | none | `game.tick_paused`, `game.speed` |

---

## 7. Event registry at a glance

| event | handler | gate | result |
|---|---|---|---|
| `on_init` | boot | — | storage, crash site, surfaces, speed; no copies |
| `on_configuration_changed` | boot | — | schema + the same boot work |
| `on_player_joined_game` | join | known identity | body moved to this server's surface; map refreshed |
| `on_player_left_game` | leave | empty | deferred surfaces created |
| `on_gui_click` | map button | target has an address | record connect; `connect_to_server` |
| `on_marked_for_deconstruction` | copy protection | non-space platform | cancel order; re-protect hub/bays |
| `on_space_platform_built_entity` | layout push | space only | UDP layout; manager pushes copies |
| `on_space_platform_mined_entity` | layout push | space only | UDP layout; manager pushes copies |
| `on_space_platform_changed_state` | state push | valid platform | UDP state/location/distance |
| `on_nth_tick(30)` | positions + cheap meta | known | 2 Hz UDP |
| `on_nth_tick(60)` | sweep, map, research, full meta | known | 1 s work; full meta every 5 s |
| `on_nth_tick(1800)` | hub dump | known | 30 s cargo pages |
| `on_nth_tick(18000)` | audit | known | 5 min totals |
| `on_research_*` | research | — | record + UDP event |

The map/console diagnostics: `server-connector-mod-platforms` reports each platform's bay
count, layout hash, asteroid count, other-entity count and protection; `-streams on|off`
is the per-server platform-stream baseline switch; `-status` reports this server's identity
and players.
