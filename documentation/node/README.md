# Node master (inside the manager process)

The API for **one** Factorio server. The node master runs one of these per instance inside
the manager process: the five planets, the space server, and any custom server the manager
adds. The earlier multi-container layouts ran a node binary per container; there is now one
binary and one process.

The manager and the node master are one program:

| Part | Is |
|---|---|
| **manager** | The interface and the brain: the topology, the shared tech tree, where each player's body is, and the saves as one artefact. Its `main` starts the node master. |
| **node master** (this package) | Each server's process, version, files, RCON connection and health, plus the interface to the mod inside it. `manager/src/node`, compiled into the same binary. |
| **server-connector-mod** | Runs inside the server, routes players between them, and reports what only Lua can see. |

The manager is the only client. No instance knows that the others exist, which is the
point: everything here is one server's own business.

## What it is not

It is not a Factorio image that runs Factorio; it is a Go package that runs Factorio as a
subprocess. The version is a runtime decision: the manager sends the fleet's build when it
starts a server or moves one, and the node fetches it. There is no version in the stack's
environment, so moving a server to a new build is an API call rather than a redeploy.

The node also does not decide what the fleet runs. The manager owns the mod set,
because no single server knows what the others run, and a node is told what to fetch.
The manager serves its own archives on the stack network, so a node fetches the exact set
even for mods that were uploaded by hand. A server refuses to start while any mod in its
set is missing: opening the world without it is a world with missing content, or a desync.

## Master mode

With `FLEET_ROOT` (or `INSTANCES_JSON`) set, the package is a master and runs many instances
inside the manager process:

- each instance keeps its Factorio install and node state at `<FLEET_ROOT>/<id>/`, and its
  game, RCON and API ports. Its **progress files are not here**: saves, mods, config and
  settings come from the active profile (`/data/profile/<name>/`), shared by every instance.
  A node starts with `runtime/<id>/config.ini`, `runtime/<id>/server-settings.json` and
  `--mod-directory profile/mods`, and `runtime/<id>/saves` is a symlink to the profile's
  `saves/`;
- `GET /instances` lists them, `POST /instances` creates one (`{id,name,game_port?,rcon_port?,api_port?}`),
  and `DELETE /instances/{id}?force=true&purge=true` removes one;
- each instance keeps every endpoint in the table below, on its own API port. Nothing inside
  a node became multi-tenant; the manager talks to an instance exactly as it always did;
- the master never starts a game. `AUTOSTART` is forced off for its instances, and the
  manager starts what it was asked to start.

The master's record file is `NODE_STATE_DIR/instances.json`; `INSTANCES_JSON` seeds it on
first start and is ignored afterwards. Without those variables the package runs exactly one
instance, as it always did.

## One loop, one queue

Everything that reaches into the game goes through **one loop**: an RCON command, a mod
call, starting or stopping the process. A handler that needs the game submits a job and
waits for its answer. That is not tidiness — RCON is a single request/response channel
and a game's console cannot be driven by two callers at once, so the queue is what stops
two HTTP requests interleaving on one connection.

The loop only does its own work when there is nothing else to do. Between jobs it
refreshes what the game can tell it — telemetry, the technology tree, and the mod's
event queue — into a cache, and every read the manager makes is answered from that
cache. So a manager polling every instance hard reads each one's cache and never makes a
game do work; and a command that takes thirty seconds (a save, a start) simply pauses the
polling instead of waiting behind it.

The technology tree is read a page at a time. A full tree does not fit in one RCON
frame once enough of it is researched, and the companion mod this stack replaced had to
chunk its reports at 4096 bytes for the same reason.

## What it serves

| Group | Endpoints |
|---|---|
| Process | `GET /health`, `GET /state`, `GET /version`, `POST /version`, `POST /start`, `POST /stop`, `POST /restart`, `POST /kill`, `POST /save`, `POST /save/create`. `POST /stop` and `/restart` never save; saving is the manager's. |
| Mod interface | `GET /events`, `GET /research`, `POST /research`, `POST /call`, `POST /body`, `POST /topology`, `POST /command` |
| Files | `GET /files/{root}`, `GET/PUT/DELETE /files/{root}/{path}` over four roots: `saves` and `mods` under the active profile, `config` at the profile root, `data` in the instance install |
| Saves | `GET /saves`, `GET/PUT/DELETE /saves/{save}`, `POST /saves/{save}/restore`, `GET /saves/{save}/level` |
| Mods | `GET /mods`, `POST /mods`, `POST /mods/toggle`, `DELETE /mods/{name}`, `GET /mods/archive` |
| Settings | `GET /config`, `GET/PUT /settings`, `GET/PUT /game-settings`, `GET /settings/defaults`, `GET/PUT /adminlist` |
| Log | `GET /log/tail`, `GET /log/stream` (Server-Sent Events) |

Paths under `/{root}/{path}` are cleaned and confined to their root, so a request
cannot name a file outside the four directories a node is willing to show.

The node holds files and runs processes; the **manager** decides what they mean. A
save header, `mod-settings.dat`, `config.ini` and a mod zip's `info.json` are decoded
by whichever side is cheaper: mostly the manager, from bytes or listings the node
serves, because that code is its own and has tests.

## Configuration

| Variable | Required | Default | Note |
|---|---|---|---|
| `RCON_PASS` | yes | — | The RCON password this node starts its server with |
| `INSTANCE` | no | `unconfigured` | Which planet (or `space`) this node handles. Pushed to the mod, which routes nobody until it arrives |
| `SERVER_NAME` | no | `Factorio Server` | The name a player sees |
| `GAME_PORT` / `RCON_PORT` | no | `34197` / `27015` | The game port binds the LAN; RCON stays on loopback |
| `FACTORIO_DIR` | no | `/opt/factorio` | Where the build, its saves, its mods and its config live |
| `FACTORIO_CACHE` | no | `/cache` | Shared downloads, so a version is fetched once per host |
| `NODE_STATE_DIR` | no | `/opt/node-state` | The mod set this node was last told, and whether it has applied it |
| `API_ADDR` | no | `0.0.0.0:8080` | Where the manager reaches it |
| `POLL_SECONDS` | no | `3` | How often the loop refreshes its cache |
| `AUTOSTART` | no | `true` | Start the server when the node starts |

## Achieving safety

The mod is reached through its own command, never `/c remote.call(...)`. `/c` and `/sc`
are *script* commands: they permanently mark the save as cheated and they echo into the
chat, so a manager polling every few seconds would fill the screen of anyone playing.
Nothing this node does on its own marks a save as cheated.

## Running it

There is no separate image, container or binary. `manager/src/node` is a package in the
manager module, and the manager's `main` calls `node.Start()` before it opens its own API.
`compose.yaml` at the repository root has one `fleet` service; the node master and the
manager run in that one process.

What a host has to state for itself — where the state lives, which address the game ports
bind, the RCON password — lives in the stack's environment. `README.md` at the root lists
them.

The same instance ids appear in the manager's `SERVERS_JSON`, because the node master has to
know which planet it holds and the manager is the one that knows they exist.

Builds and tests run from the manager module: `cd manager/src && go build ./... && go vet
./... && go test ./...`.

## License

The manager repository's license applies; this package is compiled into the manager binary.
