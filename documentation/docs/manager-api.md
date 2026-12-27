# Manager API

Routes live under `/api` unless noted. `POST /api/login` is the only open `/api` route. Every
other `/api` route requires a session cookie. `GET /internal/mods/{file}` is the node-facing
exception and has no session. A route marked **admin** requires the `admin` role and returns
403 to a `user` account. Routes marked **off** require the target server to be stopped.

Errors return a JSON string or object with an HTTP status. The source of truth is
`manager/src/api/routes.go`.

## Session, users and credentials

| Route | Access | Purpose |
| --- | --- | --- |
| `POST /api/login` | open | Sign in and receive a session cookie |
| `GET /api/logout` | session | Sign out |
| `GET /api/user/status` | session | Current user and role |
| `POST /api/user/password` | session | Change the signed-in account password |
| `GET /api/user/list` | admin | List manager users |
| `POST /api/user/add` | admin | Add a user |
| `POST /api/user/remove` | admin | Remove a user |
| `GET /api/credentials/status` | admin | Mod portal account state |
| `POST /api/credentials/login` | admin | Store a mod portal username and password |
| `POST /api/credentials/token` | admin | Store a mod portal API token |
| `GET /api/credentials/logout` | admin | Clear the stored account |

## Control and profiles

| Route | Access | Purpose |
| --- | --- | --- |
| `GET /api/control` | session | World state, profile, servers, memory and save state |
| `POST /api/control/start` | admin | Start the active profile |
| `POST /api/control/save` | admin | Save the running world and keep it running |
| `POST /api/control/save-and-stop` | admin | Save and stop every instance |
| `POST /api/control/stop` | admin | Stop without saving |
| `POST /api/control/kill` | admin | Force stop |
| `GET /api/profiles` | session | Profiles with type, size, active flag, saves and mod count |
| `GET /api/profiles/active` | session | Active profile and on-disk facts |
| `POST /api/profiles` | admin | Create a profile |
| `POST /api/profiles/world` | admin | Create a profile and generate a world |
| `POST /api/profiles/import` | admin | Import a save as a profile |
| `POST /api/profiles/{profile}/convert` | admin | Convert a Single profile to Multi |
| `GET /api/profiles/{profile}/status` | session | Profile status and server rows |
| `POST /api/profiles/{profile}/activate` | admin | Save and stop if needed, then switch the active profile |
| `POST /api/profiles/{profile}/rename` | admin | Rename a profile |
| `POST /api/profiles/{profile}/delete-challenge` | admin | Issue the eight-digit delete code |
| `DELETE /api/profiles/{profile}` | admin | Delete a profile with the code |
| `GET /api/profiles/{profile}/debug` | admin | Debug mode, checks and actions |
| `POST /api/profiles/{profile}/debug/mode` | admin | Set `{enabled}` while stopped |
| `POST /api/profiles/{profile}/debug/action` | admin | Run a Multi debug action such as `connector-sync` |
| `GET /api/profiles/{profile}/ledger` | admin | Ledger overview |
| `GET /api/profiles/{profile}/ledger/cargo` | admin | Cargo detail for one planet and side |

## Runtime

| Route | Access | Purpose |
| --- | --- | --- |
| `GET /api/profiles/{profile}/runtime/research` | session | Current research, progress, completed list and queue |
| `GET /api/profiles/{profile}/runtime/planets` | session | Live server board |
| `GET /api/profiles/{profile}/runtime/platforms` | session | Real platforms on the space server |
| `GET /api/profiles/{profile}/runtime/platforms/{index}` | session | One platform detail |
| `GET /api/profiles/{profile}/runtime/players` | session | Connected players, surfaces and inventories |
| `GET /api/players` | session | Players and bodies |
| `POST /api/players/{name}/body` | admin | Set a player's body server |
| `GET /api/research` | session | Fleet research state |

## Nodes, fleet and instances

| Route | Access | Purpose |
| --- | --- | --- |
| `GET /api/nodes` | session | Fleet board: state, identified, health, versions and tick |
| `POST /api/nodes/{node}/start` | admin | Start one instance |
| `POST /api/nodes/{node}/stop` | admin | Stop one instance |
| `POST /api/nodes/{node}/restart` | admin | Restart one instance |
| `POST /api/nodes/{node}/version` | admin | Set one instance version |
| `POST /api/fleet/start` | admin | Start the fleet |
| `POST /api/fleet/stop` | admin | Stop the fleet |
| `POST /api/fleet/kill` | admin | Force stop the fleet |
| `POST /api/fleet/pause` | admin | Pause or unpause the fleet |
| `POST /api/fleet/speed` | admin | Set one or more instance speeds |
| `POST /api/fleet/sync` | admin | Run a fleet sync |
| `GET /api/fleet/logs` | session | Manager and server logs |
| `GET /api/fleet/ledger/log` | session | Ledger log lines |
| `GET /api/fleet/events` | session | Recent fleet events |
| `GET /api/fleet/research-udp` | session | Last research update payload |
| `GET /api/fleet/config` | admin | Fleet configuration view |
| `GET /api/fleet/address` | session | Instance addresses |
| `POST /api/fleet/address` | admin | Change an instance address |
| `GET /api/instances` | session | Instance list with internal and expected fields |
| `POST /api/instances` | admin | Create an internal or external custom instance |
| `POST /api/instances/{instance}` | admin | Update a custom instance |
| `DELETE /api/instances/{instance}` | admin | Delete a custom instance |
| `GET /api/instances/{instance}/call` | admin | Read-only connector call |
| `POST /api/instances/{instance}/call` | admin | Connector call with a published function name |

## Platforms

| Route | Access | Purpose |
| --- | --- | --- |
| `GET /api/fleet/platforms` | session | Platform list |
| `GET /api/fleet/platforms/detail` | session | Platform detail and drift state |
| `GET /api/fleet/platforms/hub` | session | Hub contents |
| `GET /api/fleet/platforms/icon` | session | Item icon for the interface |
| `GET /api/fleet/platforms/sync-status` | session | Per-instance freshness |
| `POST /api/fleet/platforms/resync` | admin | Request group resync |
| `POST /api/fleet/platforms/create` | admin | Create a platform on the space server |
| `POST /api/fleet/platforms/rebuild` | admin | Rebuild planet copies from space |

## Settings, version and debug

| Route | Access | Purpose |
| --- | --- | --- |
| `GET /api/fleet/settings`, `PUT /api/fleet/settings` | admin | Canonical `server-settings.json` |
| `GET /api/fleet/settings/defaults` | admin | Default server settings |
| `GET /api/fleet/game-settings` | admin | Parsed `mod-settings.dat` view |
| `PUT /api/fleet/game-settings` | admin | Save the raw game settings file while stopped |
| `POST /api/fleet/game-settings` | admin | Apply changed settings while stopped |
| `GET /api/fleet/settings/reference`, `POST /api/fleet/settings/reference` | admin | Read or regenerate the settings reference |
| `GET /api/fleet/version`, `POST /api/fleet/version` | admin | Read or change the fleet Factorio version |
| `GET /api/fleet/version/check` | admin | Check whether a release exists |
| `GET /api/fleet/debug` | admin | Multi debug check list |
| `POST /api/fleet/debug/{check}` | admin | Run a check or rebuild action |
| `GET /api/fleet/ledger/status` | admin | Rebuild status and event details |
| `POST /api/fleet/ledger/rebuild` | admin | Start a ledger rebuild |

## Saves

| Route | Access | Purpose |
| --- | --- | --- |
| `GET /api/fleet/saves` | session | Archive list |
| `POST /api/fleet/saves/take` | admin | Take a named fleet archive |
| `POST /api/fleet/saves/convert` | admin | Convert an uploaded save |
| `GET /api/fleet/saves/convert/status` | admin | Conversion status |
| `POST /api/fleet/saves/convert/cancel` | admin | Cancel a conversion |
| `GET /api/fleet/saves/{save}` | session | Archive contents and facts |
| `GET /api/fleet/saves/{save}/download` | session | Download an archive |
| `POST /api/fleet/saves/{save}/load` | admin | Load an archive |
| `POST /api/fleet/saves/{save}/settings` | admin | Restore topology and settings from an archive |
| `POST /api/fleet/saves/{save}/measure` | admin | Measure an archive |
| `POST /api/fleet/saves/{save}/clean` | admin | Clean an archive |
| `DELETE /api/fleet/saves/{save}` | admin | Delete an archive |
| `POST /api/fleet/saves/bundle` | admin | Build a bundle |
| `POST /api/fleet/saves/restore` | admin | Restore a bundle |
| `GET /api/fleet/save` | session | Save schedule and status |
| `POST /api/fleet/save` | admin | Save now |
| `PUT /api/fleet/save/schedule` | admin | Set interval and retention |
| `POST /api/fleet/save-and-stop` | admin | Save and stop |

## Mods

| Route | Access | Purpose |
| --- | --- | --- |
| `GET /api/mods/list` | session | Installed set with protected flags |
| `POST /api/mods/toggle` | admin | Enable or disable a mod |
| `POST /api/mods/delete` | admin | Delete a mod |
| `POST /api/mods/delete/all` | admin | Delete every non-protected mod |
| `POST /api/mods/update` | admin | Update a mod |
| `POST /api/mods/upload` | admin | Upload a mod archive |
| `GET /api/mods/download` | session | Download all installed mods as one zip |
| `GET /api/mods/portal/list` | session | Browse the mod portal |
| `GET /api/mods/portal/info/{mod}` | session | Mod portal details |
| `POST /api/mods/portal/install` | admin | Install one portal mod |
| `POST /api/mods/portal/install/multiple` | admin | Install multiple portal mods |

There are no `/mods/packs/*` routes.

## Per-server routes

These routes are proxied to one node and are prefixed with `/api/n/{node}`. The `node`
segment is an instance ID such as `nauvis` or `space`.

| Route | Access | Purpose |
| --- | --- | --- |
| `GET /saves/list` | admin | List the instance live save |
| `GET /saves/dl/{save}` | admin | Download a save |
| `POST /saves/upload` | admin | Upload a save |
| `POST /saves/rm/{save}` | admin | Remove a save |
| `POST /saves/create/{save}` | admin, off | Create a save with `--create` |
| `POST /saves/mods` | admin, off | Load mods named by a save |
| `GET /saves/info/{save}` | admin | Read the save header |
| `GET /log/tail` | admin | Tail the instance log |
| `GET /config` | admin | Read the instance config |
| `POST /server/start` | admin, off | Start one instance |
| `POST /server/stop` | admin | Stop one instance |
| `POST /server/kill` | admin | Kill one instance |
| `GET /server/status` | session | Cached instance status |
| `GET /server/facVersion` | session | Instance Factorio version |
| `GET /settings` | admin | Read server settings |
| `POST /settings/update` | admin | Update server settings |
| `GET /settings/defaults` | admin | Default server settings |
| `GET /game-settings` | admin | Read game settings |
| `POST /game-settings` | admin, off | Save game settings |

## Non-API routes

| Route | Purpose |
| --- | --- |
| `GET /ws` | WebSocket for live interface updates |
| `GET /internal/mods/{file}` | Manager-hosted mod archive download for nodes. Not under `/api` and has no session. |
| `GET /`, `/control`, `/profile`, `/logs`, `/runtime`, `/login`, and the other SPA paths | Serve the React interface. Unknown paths fall back to `index.html` |

Old hand-written pages such as `/game`, `/planets`, `/platforms`, `/help` and `/saves`
redirect inside the React router.
