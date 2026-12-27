# Architecture

One manager process runs the node master inside itself. The node master owns one Factorio
process per instance. Server Connector runs in every game, with UDP Net as its local transport.
Server Manager Debug Mod runs when Debug mode is enabled for the profile.

```text
Browser UI
    |
    | HTTP and WebSocket
    v
Manager (one Go binary)
    |
    | loopback HTTP, one API per instance (8081-8086 by default)
    v
Node master (same binary)
    |
    +-- Factorio process: nauvis, vulcanus, fulgora, gleba, aquilo, space, custom instances
    |
    +-- Server Connector <--> localhost UDP RPC and events
    |
    +-- Server Manager Debug Mod <--> RCON
```

## Components

| Component | Where | Owns | Does not do |
| --- | --- | --- | --- |
| Manager | `manager/src`, `manager/app`, `manager/ui` | Profiles, topology, bodies, shared research, mod set, archives, ledger decisions, web interface | Open a game RCON connection. Decide one instance's process state. |
| Node master | `manager/src/node` | Each Factorio process, ports, RCON, files, health and one loopback HTTP API per instance | Choose fleet policy. |
| Server Connector | `server-connector-mod/` | Identity, surfaces, routing, shared research, connector platforms and cargo events inside each game | Hold fleet-wide policy. |
| Server Manager Debug Mod | `multi-manager-debug/` | Operator RCON operations, entity and prototype queries, Lua probes and console tools | Know about fleet topology or ledger policy. |
| UDP Net | `udp-net/` | Generic localhost UDP request and reply library used by the connector | Hold fleet state. |

## Data paths

- **Manager to node master:** loopback HTTP to `NODE_MASTER`. The manager reads cached node
  state and sends lifecycle, file, mod and settings calls.
- **Manager to node API:** loopback HTTP to each instance API at `8081` and up by default.
- **Node to connector:** localhost UDP RPC to the instance Lua UDP port, enabled with
  `--enable-lua-udp`. The port is the instance RCON port plus 100.
- **Connector to manager:** localhost UDP events on `127.0.0.1:8999` inside the container.
- **Node to debug mod:** RCON through the debug mod's `multi-manager-debug-call` bridge.
- **Ledger rebuild:** manager to node to debug mod RCON to a generic Lua probe. The live
  connector UDP socket is not used.

The manager also carries its own Factorio install for world conversion, archive auditing and
the game settings reference. Those jobs run in isolated workspaces with their own config and
mod copies. They do not use a live instance.

## Safety gate

Script-driven world changes wait until a server reports no connected players. The connector
checks `game.connected_players` before it creates or changes surfaces, connector platforms,
request groups or conversions. Factorio does not replicate a script world change to a
connected client. Inventory writes are replicated by the game and are the deliberate
exception.

The manager also holds events during the connector startup barrier. A half-loaded world must
not overwrite its counterpart before both sides report ready.

## Two game channels

| Path | Used for | Notes |
| --- | --- | --- |
| Connector UDP | Live identity, topology, platform events, cargo and request mirror calls, research events | The normal live path. An `identified:false` row means the identity or topology call did not land. |
| Node RCON | The debug mod RPC bridge, raw diagnostics and the narrow `server-connector-bootstrap pause` or `unpause` fallback | The debug mod and the pause bootstrap are the only RCON uses on the live path. |
| Debug mod Lua probe | Ledger rebuild dump through the debug mod over RCON | The connector's live UDP socket is not involved. |

## One process

The manager and the node master ship as one binary because the node no longer runs in a
separate container. The manager starts the node master before its own API, and the node
master starts one loopback API per instance. The manager reaches those APIs over HTTP like
any other client.

The node master never starts a game on its own. A manager request starts an instance.

## State ownership

| Location | State |
| --- | --- |
| `/data/profile/<name>/` | World state: `profile.json`, settings, mods, live saves, archives, runtime files and `meta/` |
| `/data/profile/active` | Name of the active profile |
| `/opt/fsm-data/` | Manager state: `conf.json`, `sqlite.db`, `factorio.auth`, `servers.json`, logs and selected builds |
| `/opt/node-state/instances.json` | Node master instance records, including allocated ports |
| `/fleet/<instance>/` | Per-instance Factorio install and state |
| `/cache/` | Shared Factorio download cache |

The manager is the only writer of the profile tree and the active pointer.

## Startup and steady state

At startup the manager reads its configuration, starts the node master, seeds or loads the
instance registry, ensures a profile exists, sets up authentication, loads the canonical
settings, starts the HTTP server, the fleet poller, the log fan-in, the connector layout
audit, the Lua UDP listener and the save schedule.

The manager polls each hosted node on `POLL_SECONDS`. The node serialises every game
interaction through one job loop per instance. Reads come from cached state, so a page view
does not queue work on the game.
