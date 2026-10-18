# Manager endpoints

The manager is a web app plus the fleet's brain. It runs no server and **never opens an RCON
connection** — every question about a game is answered by that server's node over HTTP. It does
hold its own Factorio, which is what converts a save and what reports the settings reference for
the fleet's mod set. Two families of route:

- **the fleet's**, which are about the world as one thing
- **the inherited OFSM ones**, which are about a single instance and are still there because
  the app grew from that

All routes need a session; those marked *admin* need the `admin` role.

## The fleet — `/api/fleet/*`

The world as one object. Nothing here names a server.

| route | what it does |
|---|---|
| `POST /fleet/start` | Start all six. |
| `POST /fleet/stop` | **Save and stop** all six. |
| `POST /fleet/kill` | Stop all six **without saving** — five saving while one is missing is a world that has moved on without a part of itself. |
| `POST /fleet/pause` | `{paused}` — hold the world still, or let it run. |
| `POST /fleet/command` | One console line to every running server; every answer comes back. |
| `GET /fleet/logs` | One tail per server, which is what the log grid reads. |
| `GET /fleet/settings` / `PUT` | The fleet's `server-settings.json` — one copy, read from any server and written to all. |
| `GET /fleet/game-settings` / `PUT` | The same for `mod-settings.dat`. |
| `GET /fleet/platforms` | What the space server's platforms are, read from where they really are. |
| `POST /fleet/sync` | Force a topology and mod-set push. |
| `GET /fleet/saves` | The fleet's saves: one archive, six servers. |
| `POST /fleet/saves/take` | Ask every server to write its save, then put all six in one archive with `fleet.json` (bodies, mods, versions). |
| `GET /fleet/saves/{save}/download` | Download one archive. |
| `POST /fleet/saves/{save}/load` | Put each server's save back from an archive, restore the bodies, start the fleet. Each server opens the file its load choice names — see `GET /fleet/load`. |
| `GET /fleet/load` | What every server opens on the next load — `archive` (the copy in the archive), `latest`, or a save name — and the saves each server holds. |
| `POST /fleet/load` | `{id, choice}` — set what one server opens. A save name is checked against that server's own list. |
| `DELETE /fleet/saves/{save}` | Remove an archive. |
| `POST /fleet/saves/bundle` / `POST /fleet/saves/restore` | The older pair behind take/load. |
| **`POST /fleet/saves/convert`** | **Convert an uploaded save** into the fleet's format. One server at a time: the save is placed on the node, the node converts it (see [node `POST /convert`](../node-api/endpoints.md)), the result is read back and the node's copy removed. The archive is written only if every server converted. |
| `GET /fleet/saves/convert/status` | How far the conversion has got, and which server it is on. |
| `POST /fleet/saves/convert/cancel` | Stop it. |

## The fleet board — `/api/nodes`

| route | what it does |
|---|---|
| `GET /nodes` | Every server's state in one call: running, identified, destinations, paused, installed mods, tick, UPS. The page's board. |
| `POST /nodes/{id}/start`, `/stop`, `/restart`, `/version` | One server, by name — for when one is out of step and the others should not be touched. |

## Inherited from OFSM

These are about a single instance and are reached through the node prefix (`/api/n/<server>/…`)
where they need one; the interface's few remaining per-machine calls use them.

| group | routes |
|---|---|
| Sessions and users | `POST /login`, `GET /logout`, `GET /user/status`, `GET /user/list`, `POST /user/*` |
| Server settings (legacy shape) | `GET /settings`, `GET /settings/defaults` |
| Game settings | `GET/POST /game-settings` — a server's `mod-settings.dat`, read and written through its node; `GET /config` |
| Settings reference | `POST /game-settings/dump` — the manager runs **its own** Factorio with `--dump-data` over its own copy of the fleet's mods and stores what the enabled mods declare at `<state>/mod-settings-reference.json`. No server is asked anything, and none needs a build installed. The server named in the path is handed the `mod-settings.dat` the run wrote, but only when it has none. |
| Saves (per-server) | `GET /saves/list`, `GET /saves/info/{save}`, `GET /saves/dl/{save}` |
| Mods | `GET /mods/list`, `POST /mods/toggle`, `/mods/delete`, `/mods/upload`, `GET /mods/download`, the portal routes (`/mods/portal/*`), and mod packs (`/mods/packs/*`) |
| Credentials | `GET /credentials/status`, `POST /credentials/login`, `POST /credentials/token`, `GET /credentials/logout` — the mod portal account |
| Misc | `GET /players`, `GET /research`, `GET /server/status`, `GET /server/facVersion`, `GET /log/tail`, `POST /command` |
