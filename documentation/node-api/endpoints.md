# Node API

One node per server, six of them. Binds `:8080` inside its container; the manager reaches it
by container name (`http://fmp_<id>:8080`). Plain JSON over HTTP. The node **owns** a Factorio
instance and reaches it [over RCON](../game-interface/README.md), never by writing its stdin.

## Process

| route | what it does |
|---|---|
| `GET /health` | Is the game running, is it identified, version, uptime, ports, installed mods. Cheap; safe to poll. |
| `GET /state` | The cached picture: research, telemetry (players, destinations, paused), pending events. Filled by the node's own loop, not read on demand. |
| `GET /version` / `POST /version` | The installed Factorio build / install another. |
| `POST /start` | Start the game, optionally on a named save (`{version, save}`). Refused if one is already running. |
| `POST /stop` | **Save, then quit.** |
| `POST /kill` | Stop without saving. For when saving would be worse than losing the ticks. |
| `POST /restart` | Stop (save) and start again. |

## Playing and controlling

| route | what it does |
|---|---|
| `POST /command` | One console line, over RCON. |
| `POST /call` | The mod interface: `{fn, args}` is forwarded to the mod and its answer returned. Everything in-game is reached through this. |
| `POST /body` | Tell this node a player's body is here (the manager's body tracker, pushed down). |
| `POST /topology` | The fleet's servers, so the mod knows where to route a player. |

## Saves

| route | what it does |
|---|---|
| `GET /saves` | List saves with sizes and times. |
| `GET /saves/{save}` | Download one. |
| `PUT /saves/{save}` | Put one there (raw body). |
| `PUT /saves/{save}/restore` | Put one there **as the world** — it supersedes the others, so a newer autosave cannot win on the next start. |
| `DELETE /saves/{save}` | Remove one. |
| `GET /saves/{save}/level` | The save header, without shipping the whole archive. |
| `POST /save` | Ask the running game to write its save now. |
| `POST /save/create` | Create a fresh save. |
| **`POST /convert`** | **Convert a placed save into this server's world.** The node drives the sequence itself: stop, start on the save, wait until the game answers, walk every surface except the one it keeps and call the mod to clear each, save, stop. Body `{save, keep}`; for `keep: "space"` the platform surfaces are kept. |

## Research

| route | what it does |
|---|---|
| `GET /research` | The cached research state. |
| `POST /research` | Set this server's research; the manager pushes the fleet's shared bar. |

## Mods, settings, files

| route | what it does |
|---|---|
| `GET /mods` | Installed mods, with the facts out of their own `info.json`. |
| `POST /mods`, `POST /mods/toggle`, `DELETE /mods/{name}` | Install / enable / remove. |
| `GET /mods/archive` | This node's whole mod set, for the manager to compare against the fleet's. |
| `GET /settings` / `PUT /settings` | `server-settings.json`. |
| `GET /settings/defaults`, `GET/POST /settings-reference*` | The game's own example values. |
| `GET /game-settings` / `PUT /game-settings` | `mod-settings.dat`. |
| `GET /config`, `GET /adminlist` / `PUT /adminlist` | Instance config and the admin list. |
| `GET/PUT/DELETE /files/{root}/{path...}` | Browse and edit the mounted roots. |
| `GET /log/tail`, `GET /log/stream` | The game's log, from the ring the node keeps. |

## Platforms

| route | what it does |
|---|---|
| `GET /platforms` | What this server's platforms are — cached in the node's loop, served from there. |
| `POST /platforms/mirror` | The manager's platform list; the mod makes this server's copies match it. |

## Events

| route | what it does |
|---|---|
| `GET /events` | In-game events the mod queued — a player looked somewhere, a research changed — drained by the node over RCON. |
