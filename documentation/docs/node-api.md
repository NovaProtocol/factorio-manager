# Node API

Each hosted instance has one loopback HTTP API. The node master allocates these from
`API_PORT_BASE`, default `127.0.0.1:8081` through `8086`. The manager is the only client. The API
uses JSON over HTTP. The manager checks admin access before it calls these routes.

The node master also serves its own small API on `MASTER_ADDR`, default `0.0.0.0:8080` inside the
container. It manages instance records:

| Route | Purpose |
| --- | --- |
| `GET /health` | Master health |
| `GET /instances` | List instance records |
| `POST /instances` | Provision a new instance record and node API |
| `DELETE /instances/{id}` | Remove an instance record |

## Health and lifecycle

| Route | Purpose |
| --- | --- |
| `GET /health` | Running, identified, version, ports, uptime and installed mods |
| `GET /state` | Cached research, telemetry and pending events |
| `GET /version` | Installed Factorio build |
| `POST /version` | Install and select a build |
| `POST /start` | Start on a save (`{save, version}`) |
| `POST /stop` | Save and quit |
| `POST /kill` | Stop without saving |
| `POST /restart` | Stop, save and start |
| `POST /save` | Ask the running game to write its save now |
| `POST /save/create` | Create a fresh save with `--create` |
| `POST /pause` | Pause or unpause the running game |

## Mod interface

| Route | Purpose |
| --- | --- |
| `POST /call` | `{mod, fn, args}`. The default `server-connector` uses Lua UDP. `multi-manager-debug` uses RCON `/multi-manager-debug-call` |
| `POST /topology` | Push fleet destinations to the connector |
| `POST /body` | Push a player's body location |
| `GET /events` | Cached connector events |
| `GET /research` | Cached research state |
| `POST /research` | Apply shared research to the instance |
| `POST /rcon` | Internal raw RCON diagnostic: `{command}` returns `{output}` |

The node starts each game with the shared profile mod set before start. The connector's pause
bootstrap uses the narrow RCON command `server-connector-bootstrap pause|unpause`.

## Files and saves

| Route | Purpose |
| --- | --- |
| `GET /files/{root}` | List one root: `saves`, `mods`, `config` or `data` |
| `GET /files/{root}/{path...}` | Read a file |
| `PUT /files/{root}/{path...}` | Write a file |
| `DELETE /files/{root}/{path...}` | Delete a file |
| `GET /saves` | List saves |
| `GET /saves/{save}` | Download a save |
| `PUT /saves/{save}` | Upload a save |
| `PUT /saves/{save}/restore` | Make a save the next start target |
| `DELETE /saves/{save}` | Remove a save |
| `GET /saves/{save}/level` | Read only the save header |

Paths under a root are cleaned and confined to the root. A request cannot escape the four roots.

## Mods

| Route | Purpose |
| --- | --- |
| `GET /mods` | Installed mod set |
| `GET /mods/archive` | Installed mod archives |
| `POST /mods` | Apply a desired mod set |
| `POST /mods/toggle` | Enable or disable a mod |
| `DELETE /mods/{name}` | Remove a mod |

## Settings, config and logs

| Route | Purpose |
| --- | --- |
| `GET /config` | Instance config |
| `GET /settings/defaults` | Server settings defaults |
| `GET /settings` | Server settings |
| `PUT /settings` | Write server settings |
| `GET /game-settings` | Parsed or raw game settings |
| `PUT /game-settings` | Write `mod-settings.dat` |
| `GET /adminlist` | Factorio admin list |
| `PUT /adminlist` | Write Factorio admin list |
| `GET /log/tail` | Log tail |
| `GET /log/stream` | Server-sent log stream |

## Platforms

| Route | Purpose |
| --- | --- |
| `GET /platforms` | Cached platform list |
| `POST /platforms/mirror` | Legacy whole-list mirror, retained for compatibility |

Connector platform policy is per connector in the manager, not a whole-list mirror.

## Notes

- The node master starts one node API per instance. There is no separate node container or binary.
- The manager never calls a game directly. Everything above is loopback HTTP.
- One job loop per instance serializes RCON, mod calls, starts and saves. HTTP reads are served
  from cached state.
- A tick-paused save is woken through the narrow `server-connector-bootstrap pause|unpause` RCON
  fallback.
