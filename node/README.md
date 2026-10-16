# server-connector-node

The API for **one** Factorio server, in its own container. Five planets and one for
the whole of space means six of these.

It is one of three parts:

| Part | Is |
|---|---|
| **node** (this) | One server's process, version, files, RCON connection and health, plus the interface to the mod inside it. |
| **manager** | The interface and the brain: the topology, the shared tech tree, where each player's body is, and the saves as one artefact. |
| **server-connector-mod** | Runs inside the server, routes players between them, and reports what only Lua can see. |

The manager is the only client. No node knows that the others exist, which is the
point: everything here is one server's own business.

## What it is not

It is not a Factorio image that runs Factorio; it is a Go API that runs Factorio as a
subprocess. The version is a runtime decision: a node fetches the build named by
`FACTORIO_VERSION` and can swap it for another through the API, so moving one server
to a new build is an API call rather than a redeploy of the stack.

The node also does not decide what the fleet runs. The manager owns the mod set,
because no single server knows what the others run, and a node is told what to fetch.

## One loop, one queue

Everything that reaches into the game goes through **one loop**: an RCON command, a mod
call, starting or stopping the process. A handler that needs the game submits a job and
waits for its answer. That is not tidiness — RCON is a single request/response channel
and a game's console cannot be driven by two callers at once, so the queue is what stops
two HTTP requests interleaving on one connection.

The loop only does its own work when there is nothing else to do. Between jobs it
refreshes what the game can tell it — telemetry, the technology tree, and the mod's
event queue — into a cache, and every read the manager makes is answered from that
cache. So a manager polling six nodes hard reads six caches and never makes a game do
work; and a command that takes thirty seconds (a save, a start) simply pauses the
polling instead of waiting behind it.

The technology tree is read a page at a time. A full tree does not fit in one RCON
frame once enough of it is researched, and the companion mod this stack replaced had to
chunk its reports at 4096 bytes for the same reason.

## What it serves

| Group | Endpoints |
|---|---|
| Process | `GET /health`, `GET /state`, `GET /version`, `POST /version`, `POST /start`, `POST /stop`, `POST /restart`, `POST /kill`, `POST /save`, `POST /save/create` |
| Mod interface | `GET /events`, `GET /research`, `POST /research`, `POST /call`, `POST /body`, `POST /topology`, `POST /command` |
| Files | `GET /files/{root}`, `GET/PUT/DELETE /files/{root}/{path}` over four roots: `saves`, `mods`, `config`, `data` |
| Saves | `GET /saves`, `GET/PUT/DELETE /saves/{save}`, `POST /saves/{save}/restore`, `GET /saves/{save}/level` |
| Mods | `GET /mods`, `POST /mods`, `POST /mods/toggle`, `DELETE /mods/{name}`, `GET /mods/archive` |
| Settings | `GET /config`, `GET/PUT /settings`, `GET/PUT /game-settings`, `GET /settings/defaults`, `GET /settings-reference`, `POST /settings-reference/dump`, `GET/PUT /adminlist` |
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
| `FACTORIO_VERSION` | no | `stable` | Fetched at start if it is not already on disk |
| `FACTORIO_DIR` | no | `/opt/factorio` | Where the build, its saves, its mods and its config live |
| `FACTORIO_CACHE` | no | `/cache` | Shared downloads, so a version is fetched once per host |
| `NODE_STATE_DIR` | no | `/opt/node-state` | The mod set this node was last told, and its cached settings reference |
| `API_ADDR` | no | `0.0.0.0:8080` | Where the manager reaches it |
| `POLL_SECONDS` | no | `3` | How often the loop refreshes its cache |
| `AUTOSTART` | no | `true` | Start the server when the node starts |

## Achieving safety

The mod is reached through its own command, never `/c remote.call(...)`. `/c` and `/sc`
are *script* commands: they permanently mark the save as cheated and they echo into the
chat, so a manager polling every few seconds would fill the screen of anyone playing.
Nothing this node does on its own marks a save as cheated.

## Running it

This directory is one part of a single stack. The stack, and the manager that tells these
nodes what the others are, are described by `compose.yaml` at the repository root: six
services from this directory's image, one per planet plus one for space, and the manager
beside them.

What a host has to state for itself — where the state lives, which address the game ports
bind, the RCON password — lives in the stack's environment. `README.md` at the root lists
them.

The same six ids appear in the manager's `SERVERS_JSON`, because a node has to know
which planet it is and the manager is the one that knows they exist.

Builds and tests run directly: `go build ./...`, `go vet ./...`, `go test ./...`.

## License

MIT, see [LICENSE](LICENSE).
