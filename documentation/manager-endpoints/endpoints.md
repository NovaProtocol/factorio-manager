# Manager endpoints

The manager is a web app plus the fleet's brain. It runs no server and **never opens an RCON
connection** — every question about a game is answered by that server's node over HTTP. It does
hold its own Factorio, which is what converts a save and what reports the settings reference for
the fleet's mod set. Two families of route:

- **the fleet's**, which are about the world as one thing
- **the inherited OFSM ones**, which are about a single instance and are still there because
  the app grew from that

All routes need a session; those marked *admin* need the `admin` role.

## Profiles — `/api/profiles`

A profile is the whole world state: mods, settings, live saves, autosave history, conversion
source and the per-instance runtime files. The active profile is `/data/profile/active`.

| route | what it does |
|---|---|
| `GET /profiles` | Every profile, with the active flag, size, live saves, autosaves and mod count. |
| `GET /profiles/active` | The active profile and its on-disk facts. |
| `POST /profiles` *admin* | `{name}` — create with defaults: example settings, map-gen, the connector mod, empty saves/autosaves. |
| `POST /profiles/{name}/activate` *admin* | Save and stop the running fleet if needed, then switch the active pointer and reset the runtime caches. A failed save aborts the switch. |
| `DELETE /profiles/{name}` *admin* | Delete an inactive profile. The active one is refused. |
| `POST /profiles/import` *admin* | Multipart `{name, savefile}`: create the profile, keep the upload as `original_save.zip`, convert it into live saves + an import bundle, and leave it active. Requires the fleet stopped. |

## The fleet — `/api/fleet/*`

The world as one object. Nothing here names a server.

| route | what it does |
|---|---|
| `POST /fleet/start` | Start all six. Each server opens its own `saves/<instance>.zip`; there is no "load latest" across the shared directory. |
| `GET /fleet/save` | Saving as the manager sees it: `interval_minutes` (0 is off), `retention`, `last_saved_at`, the last archive, and whether a save is running. |
| `POST /fleet/save` | Save the world now: require every hosted server running, pause them, ask each for its own live save, wait for the files, bundle them into `autosave/manual-<timestamp>.zip`, verify it, unpause. The manager owns saving — the game's own autosave is off. |
| `POST /fleet/save-and-stop` | The same save, then kill every server: the live saves and the bundle are on disk, so a stop would only write them again. |
| `PUT /fleet/save/schedule` | `{interval_minutes, retention}` — how often the manager saves on its own, and how many `auto-*` bundles to keep. 0 minutes turns it off; manual/import bundles are never rotated. |
| `POST /fleet/stop` | Stop all six **without saving**. The interface offers Save and stop instead; this route stays for scripts. |
| `POST /fleet/kill` | Stop all six **without saving** — five saving while one is missing is a world that has moved on without a part of itself. |
| `POST /fleet/pause` | `{paused}` — hold the world still, or let it run. |
| `POST /fleet/command` | One console line to every running server; every answer comes back. |
| `POST /fleet/speed` | `{speeds: {<server>: n}}` — the simulation speed, per server. Set through the **server-connector mod's own command** (`set_speed`), because a console line that is not a registered command is chat: it changes nothing and returns no error. Stored by the manager and put back on every start, and the mod keeps its own copy in its storage, so a restart comes back at its speed rather than at 1x. A server that is down takes the value and applies it when it next starts. An archive's `metadata.json` carries the speeds too, so loading a world restores the speeds it was saved at. Range 0.1 to 100. |
| `GET /fleet/logs` | `{manager: [...], servers: {<instance>: [...]}}` — the manager's own log beside each server's. |
| `GET /fleet/config` | The active profile's `config.ini`, parsed. |
| `GET /fleet/settings` / `PUT` | The active profile's `server-settings.json` — one canonical copy. Nodes read it through their runtime settings on start. |
| `GET /fleet/game-settings` | The active profile's `mod-settings.dat`, parsed with each setting's declaration. |
| `PUT /fleet/game-settings` / `POST` | Write the file, or `POST {changes}` to edit it. Requires every hosted server stopped: the game holds `mod-settings.dat` open. |
| `GET /fleet/platforms/hub?planet=` | The live connector hub rows for one planet: item, quality, group, count, requested. |
| `GET /fleet/version` | The fleet's Factorio version, whether it is installed in the manager, and whether the bundled fallback is what is in use. |
| `POST /fleet/version` | `{version}` — the build the whole fleet runs. Installs it in the manager and asks every hosted server to install it; a running server restarts on it. A server that cannot be reached keeps the version and gets it on its next start. |
| `GET /fleet/version/check?version=` | Whether a typed version is a real release and whether it is already installed. This is what the interface's live tick or cross reads. |
| `GET /fleet/settings/reference` | The fleet's settings reference and whether it still describes the enabled mods. The manager's own file; no node is asked. |
| `POST /fleet/settings/reference` | Take a new reference by spawning the manager's own Factorio, on the fleet's selected version, in a workspace of its own — a copy of the fleet's mods and a config that keeps the run's log, script output and `mod-settings.dat` there. Nothing lands in the install or the live mod set, so it runs with no node and while the fleet is up. The `mod-settings.dat` it writes is handed, best-effort, to servers the board says are reachable and stopped. |
| `GET /fleet/platforms` | What the space server's platforms are, read from where they really are. |
| `POST /fleet/sync` | Force a topology and mod-set push. |
| `GET /fleet/saves` | The active profile's autosave history: `auto-*`, `manual-*` and `import-*` bundles. |
| `POST /fleet/saves/take` | The older name for one bundle: ask every server to write its live save, then put every hosted instance — core and internal custom — in one archive with `fleet.json`. `POST /fleet/save` is the interface's path. |
| `GET /fleet/saves/{save}/download` | Download one archive. |
| `GET /fleet/saves/{save}` | What an archive holds: its entries and sizes, the `fleet.json` structure (topology, build, settings, worlds, per-world speeds, mod list), the measurements, and every custom world/surface or mod-set difference it has against the current settings. |
| `POST /fleet/saves/{save}/settings` | Put the fleet's structure/settings back to what the archive says: custom instances and surfaces, the build, the mod set, the per-world speeds, and the server/game settings. It is the explicit way to make room for a custom world in the archive before loading it. |
| `POST /fleet/saves/{save}/load` | Put the whole archive back: each entry is written to `profile/saves/<instance>.zip` (the core planets, space, and any internal custom world it carries), the bodies/speeds go back to the manager, then the fleet starts on those live saves. An entry whose instance the current settings do not have is skipped; the page warns before the load and offers the settings restore. |
| `DELETE /fleet/saves/{save}` | Remove an archive. |
| `POST /fleet/saves/bundle` / `POST /fleet/saves/restore` | The older pair behind take/load. |
| **`POST /fleet/saves/convert`** | **Convert an uploaded save** into the active profile's format. The manager runs its own game on the fleet's selected version, in a workspace of its own, once per server: the save is cut down to what that server keeps, measured, and written into one import bundle. No node is started, asked or written to. `POST /profiles/import` is the interface's path and keeps `original_save.zip`. |
| `GET /fleet/saves/convert/status` | How far the conversion has got, and which server it is on. |
| `POST /fleet/saves/convert/cancel` | Stop it. |
| `POST /fleet/saves/{save}/measure` | **Audit** an archive: load each world in the manager's own game at 1x, take its RAM, peak and UPS, check its surfaces, and rewrite only `metadata.json`. The archive is the manager's; no node is read or written. |
| `POST /fleet/saves/{save}/clean` | Strip each world in an archive back to its own planet in the manager's own game, and rewrite the archive. Same independence as the audit and the conversion. |

## The fleet board — `/api/nodes`

| route | what it does |
|---|---|
| `GET /nodes` | Every server's state in one call: running, identified, destinations, paused, installed mods, tick, UPS. The page's board. |
| `POST /nodes/{id}/start`, `/stop`, `/restart`, `/version` | One server, by name — for when one is out of step and the others should not be touched. |

## Instances — `/api/instances`

The fleet is data: `<state>/servers.json` is what the manager runs after the first boot, and
these routes change it.

| route | what it does |
|---|---|
| `GET /instances` | Every instance, with `internal` (this manager hosts it) and what the board expects of it. |
| `POST /instances` | Add a custom server. Internal: the node master provisions it and the manager adopts its API. External: `{name, address, internal: false}` and nothing else — `address` is the game port a client dials. |
| `POST /instances/{id}` | Rename, re-address, or flip hosting. Making an instance external drops the research, editor, surfaces and stored speed the manager held for it; a request naming those on an already-external instance changes none of them. |
| `DELETE /instances/{id}` | Remove a custom server. An external one is removed from the fleet; nothing on the other machine is touched. |

**An external instance is a relay destination, not a managed server.** It is never polled,
started, saved or pushed to, it is not a row on Controls or in a save, and every node-scoped
call for it answers 409. The only thing it adds is one topology entry — name, address and kind —
which the mod turns into a button on the in-game map. A click connects the player to that
address, which is the whole of the manager's involvement.

## Inherited from OFSM

These are about a single instance and are reached through the node prefix (`/api/n/<server>/…`)
where they need one; the interface's few remaining per-machine calls use them.

| group | routes |
|---|---|
| Sessions and users | `POST /login`, `GET /logout`, `GET /user/status`, `GET /user/list`, `POST /user/*` |
| Server settings (legacy shape) | `GET /settings`, `GET /settings/defaults` |
| Game settings | `GET/POST /game-settings` — a server's `mod-settings.dat`, read and written through its node; `GET /config` |
| Saves (per-server) | `GET /saves/list`, `GET /saves/info/{save}`, `GET /saves/dl/{save}` |
| Mods | `GET /mods/list`, `POST /mods/toggle`, `/mods/delete`, `/mods/upload`, `GET /mods/download`, the portal routes (`/mods/portal/*`), and mod packs (`/mods/packs/*`) |
| Credentials | `GET /credentials/status`, `POST /credentials/login`, `POST /credentials/token`, `GET /credentials/logout` — the mod portal account |
| Misc | `GET /players`, `GET /research`, `GET /server/status`, `GET /server/facVersion`, `GET /log/tail`, `POST /command` |
