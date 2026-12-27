# Transport and platforms

## Live connector path: UDP

Server Connector registers its call table with UDP Net. The node sends request and reply
datagrams to the instance Lua UDP port, enabled with `--enable-lua-udp`. The port is the
instance RCON port plus 100. By default that is `27200` to `27205` for the core fleet.

The connector pushes events to the manager UDP listener at `127.0.0.1:8999` inside the
container. Set `LUA_UDP_PORT` to change the listener port.

```text
Manager --loopback HTTP--> Node master --UDP RPC--> Server Connector
Manager <--UDP events on 8999---------------------------+
```

The connector sends these kinds of events:

| Event | Meaning |
| --- | --- |
| `connector_state` | Connector hub state, cargo, requests, buffer and pad state |
| `connector_pod` | A cargo pod delta leaving or arriving at a hub |
| `connector_bay` | A bay build or removal on a connector hub |
| `connector_deleted` | A connector hub was removed |
| `research_event` | Research started, finished, queued, cancelled or reversed |
| `research_level` | One level-based technology's level and current research on a rotation |
| `research` | Current research and progress when it moved |
| `server_heartbeat` | Per-second server status push |
| `server_menu_open` | A client opened the multiplayer menu; the manager requests a status push |

The node keeps one narrow RCON fallback, `server-connector-bootstrap pause` or
`unpause`, for a save that opens tick-paused. The fallback carries no state. It is the only
connector RCON exception on the live path.

Identity and topology travel over the same UDP path. The connector does nothing until it
knows its instance name and the fleet topology. A server that has not received them logs
`[unconfigured]` and the board reports `identified:false`. An `identified:false` row on a
running connector 0.41.3 fleet means the identity or topology call did not land.

## Debug mod path: RCON

Server Manager Debug Mod adds one operator command and one internal RPC command:

- `/debug ...` is the RCON operator interface.
- `/multi-manager-debug-call {json}` is the manager bridge.

The node's `POST /call` route selects the transport by mod name:

| `mod` value | Transport |
| --- | --- |
| `server-connector` (the default) | UDP to the connector Lua port |
| `multi-manager-debug` | RCON to `/multi-manager-debug-call` |
| converter or internal mod | RCON to `/<mod>-call` |

The ledger rebuild sends a generic `probe lua` operation through this path. The Lua program
reads connector platforms, hub cargo and requests. The debug mod does not contain ledger
logic.

The node also has a loopback-only `POST /rcon` diagnostic route for a mod-registered command
that is not exposed through the RPC table. It returns `{output}`. The interface does not use
it for ordinary actions.

## Why not script commands

`/c` and `/sc` mark a save as cheated and echo into chat. The connector's UDP call surface
avoids both. The debug mod registers explicit RCON handlers instead of using script commands.

## Connector platforms

The fleet keeps one connector platform per planet on both sides:

| Side | Connector name |
| --- | --- |
| Planet save | `~Space Platforms` |
| Space save | `~[planet=<id>] <Planet> Hub` |

Legacy names without the leading `~` are recognised and renamed in place. The connector is
the only platform cargo and request mirror. Other platforms belong to the space server's own
game.

A connector platform holds only its hub and cargo bays. A player entity that is neither is
mined and refunded. The hub and bays remain operable enough for a player to remove a bay or
delete the platform, and the manager mirrors the result. Bay builds and removes after
startup arrive as `connector_bay` events. A minute bay-count audit catches a lost event.

### Request groups

The connector enforces two manual request groups:

| Planet side | Space side |
| --- | --- |
| `~Incoming (Space to Planet)` | `~[space-location=solar-system-edge] Space to [planet=<id>] <Planet>` |
| `~Outgoing (Planet to Space)` | `~[planet=<id>] <Planet> to [space-location=solar-system-edge] Space` |

A legacy Buffer group is cleared. The landing pad carries only the Incoming group. The mod
forces `max=nil` and rewrites `all` to the group's allowed source.

### Cargo pods

A pod leaving or arriving at a connector hub is a delta. The connector records the pod
before launch in `storage.pod_queue`, pushes it as `connector_pod`, and replays the queue.
The manager deduplicates by event id for an hour and applies the delta to the counterpart.
It compares the returned hub weight and triggers a targeted resync on a mismatch.

A request edit carries no cargo, so it cannot undo a pod that landed between the read and
the write. The request-only path leaves layout alone.

### Startup reconcile

At fleet start the manager pauses the fleet, reads both sides of every connector, chooses a
canonical state (higher Lamport clock, or the planet side on a tie), applies it, compares
weights and resumes. Live events during the startup barrier are held so a half-loaded world
cannot overwrite its counterpart.

Deleting a hub deletes the counterpart and recreates both sides hub-only. A duplicate
connector is removed so only one connector per planet exists.

### Platform runtime views

**Runtime > Platforms** reads the real platforms from the space server through the manager
and shows platform requests, hub contents and schedule when the Factorio build exposes it.

The manager also keeps a platform store fed by `platform_*` events and connector pushes. The
fleet platform routes under `/api/fleet/platforms` expose the store, audit drift, freshness,
a resync and platform creation. A platform create request executes on the space server and
then mirrors to the launch planet.

## Research flow

Each planet save keeps its own copy of the shared tech tree, so the copies can drift. The
ledger owns the fleet's level for level-based technologies. The connector pushes research
events, plus one rotated level per second and a current research event when the research
changes. The manager keeps the highest level any planet reports and raises a planet that is
behind. It never lowers a level. Each planet chooses its own current research, and the
manager records that for the Ledger page without writing it to another planet.

## Failure model

- A dropped UDP datagram is repaired by a later state push or the replay queue.
- A missing identity or topology leaves the connector inert. The board reports
  `identified:false`.
- A failed RCON call returns an error. The rebuild retry loop records the failure and keeps
  polling until its attempt limit.
- A tick-paused save is woken by the narrow connector bootstrap pause or unpause fallback.
- A load or start pushes topology and the mod set again before it waits for the connector.
