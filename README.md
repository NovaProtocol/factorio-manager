# FactorioMultiServer

Running Space Age as **dedicated servers**, one per planet plus one for space, with a single
interface in front of them. The six core servers are `nauvis`, `vulcanus`, `gleba`, `fulgora`,
`aquilo` and `space`; the topology can also hold custom instances, and this deployment currently
has a seventh, `blueprint-world`.

A player's body lives on one planet. Joining that planet's server puts them in it; joining any
other puts them into the game's own remote view, so they can look, chart and place ghosts but
not touch anything. Opening remote view onto another planet and clicking it moves them there,
because that is the picker the game already has.

## The parts

| Directory | Is |
|---|---|
| `manager/` | The interface, the brain, and the node master — one binary and one process. The topology, the shared tech tree, where each player's body is, the saves as one artefact, and the node master that owns each Factorio instance's process, files, UDP socket and health. The Compose file, image definition and entrypoint live here too, so this directory is a complete stack on its own. |
| `server-connector-mod/` | Runs inside each server, routes players between them, and reports what only Lua can see. Its own repository, distributed as a release. |
| `udp-net/` | Generic localhost UDP transport used by the connector. Its own repository and release. |
| `multi-manager-debug/` | Operator-only RCON debug channel, pinned by the manager alongside the connector. Its own repository and release. |
| `FleetDocs/` | The fleet documentation site and source bundle: Markdown in `FleetDocs/content/`, generated into `FleetDocs/site/`, with `rebuild.py` able to reconstruct and build the manager and mod from the docs alone. Kept local and never pushed. |
| `temp/` | Autosaves, converted archives and scratch. Never committed. |

**The manager and the node master are one process.** The manager binary starts the node
master before it opens its own API; the node master starts every instance's API and owns the
Factorio subprocesses. The manager's own handlers still have no RCON connection and never
talk to a game directly: they reach the node master over loopback HTTP. That is what keeps
RCON in one place per server, and it is why the servers can be restarted, upgraded or moved
independently.

It does hold its own copy of Factorio, and its own copy of the fleet's mods. Both exist for the
things that are the manager's alone: converting a save into the fleet's format, auditing or
cleaning an archive, and reporting what the enabled mods declare so the settings editor knows what
can be set. Each job spawns its own game in a workspace of its own — its own mod copy and config
— so none writes into the install or the live mod set. **None of them needs a running node**:
the saves are the manager's archives and the mod set is the manager's own file, so a stopped
node master cannot stop a conversion, an audit, a clean or a settings reference.

The mod is not a directory in the public tree: it is a release the manager installs, fetched from
`NovaProtocol/server-connector-mod`. A manager with no mod set of its own seeds one with the
connector mod's pinned build, so a first start works with nothing configured.

## Profiles

Progress is one directory: `/data/profile/<profile-name>/`. Everything that belongs to the
world lives under it, and switching the active profile switches all of it at once:

```
profile.json            name, created, build, import source, type
config.ini              canonical Factorio config
server-settings.json    canonical fleet settings
map-gen-settings.json   seed/presets for a fresh world
mods/                   one shared mod directory for every instance
saves/<instance>.zip    live world per server, loaded on start
autosave/               bundled saves: auto-*, manual-*, start-*, import-*
original_save.zip       the uploaded world before conversion
meta/                   schedule, speeds, bodies, loaded archive, settings reference
runtime/<instance>/     generated config, settings and the saves symlink
```

`/data/profile/active` names the active profile. The manager is the only writer; a node starts
with the profile's runtime files and writes its own save into `saves/`. For a Multi Server
profile the game's own autosave stays off: the manager pauses the fleet, asks every server to
write its live save, bundles them into `autosave/`, verifies the archive, and unpauses. A stop on
its own writes nothing. A Single Server profile keeps Factorio's own autosave and auto-pause
settings, which are editable on **Profile → Server settings**.

**Profile types.** A profile is either **Multi Server** (`"type":"multi"`, the existing fleet
behaviour) or **Single Server** (`"type":"single"`). Both are created from the same New profile
form. A Single Server profile may either import a save or use **Make new save**, which creates the
profile without an upload; the node runs `--create` on the first start, using the profile's map
settings and installed mods, and then loads `saves/nauvis.zip`. A Multi Server profile may import
a save or also use **Make new save**: the manager generates one source world, pre-creates every
Space Age planet surface, and converts it into the six fleet saves. A Multi Server profile can
also be created from a Single Server profile with **Convert to Multi Server**; the new profile is
named `<solo>_converted`, then `<solo>_converted1` if necessary.

A Single Server import does **no conversion**: it keeps the uploaded archive as
`original_save.zip` and writes it unchanged to `saves/nauvis.zip`. The manager reads the save's
own mod list and copies the exact builds held by the active profile, plus the connector in solo
mode. It writes a matching `mod-list.json` for the built-in and copied mods. The manager
withholds the fleet topology from a solo profile; the connector then reports UPS/RAM and accepts
speed changes, but creates no planet connectors, server selector, custom surfaces or fleet
research. Control starts only the `nauvis` slot; manual save and save-and-stop operate on that
one instance. Runtime pages are unavailable and the Autosaves tab is hidden. **Advanced** for a
solo profile shows one `World` speed row and one `Server Instance`, with custom servers hidden.
A modded save whose exact builds are not held by the active profile needs those mods added to
the profile's `mods/` directory before it will open; a vanilla save works immediately. Existing
profiles with no `type` in `profile.json` are treated as Multi Server.

The interface has four sidebar groups. **Control** is the only start surface: world status,
start, manual save, save and stop, force stop, and overall host memory. **Profile** is the
profile index (including the Type column) and the per-profile management pages
(`/profile/<name>/status|mods|settings|game-settings|autosaves|advanced`), including import,
rename and the eight-digit-code delete flow. A Single Server profile omits the Autosaves tab.
**Logs** is the manager and every server in one reading pane. **Runtime** is a gate:
when the fleet is stopped it says "Server not running"; when it is running it redirects to
`/profile/<active>/runtime/research`, with read-only research, planets, platforms and players
pages. A Single Server profile hides the Runtime navigation item and shows an explicit “Runtime
unavailable” page if the route is opened directly. The profile selector lives in the header; no
selected profile means Start is disabled.

## What it does that one server cannot

* **Servers** — every node at a glance, with health, version, players, tick and the buttons to
  start, stop, restart or move one to another Factorio build.
* **Research** — one tech tree across the fleet. A split world gives every save its own
  copy of the tree, so this is where they are added back together: each planet's science
  is summed onto one shared bar and the result is pushed back to all of them.
* **Saves as one archive** — every server is asked to write its save now, and all of them
  arrive as a single archive. Its `fleet.json` carries the structure the world lived in —
  the instances, their custom surfaces, the build, the mod set and the settings — and an
  internal custom instance's own save travels unchanged. Loading one checks it against the
  current settings and warns before a custom world or surface is left behind.
* **The manager owns saving on a fleet** — for a Multi Server profile the game's own autosave is
  forced off and the manager takes the save instead: pause the fleet, ask each server for its
  save, wait for the writes, collect them into one archive, read that archive back to be sure it
  is whole, and unpause. The live save per server is `saves/<instance>.zip`; the history is
  `autosave/*.zip` under the active profile. The schedule and retention are the manager's,
  because independent autosaves are different moments of one world. A stop on its own never
  writes a save; save-and-stop saves first. A Single Server profile is not forced: its own
  autosave interval, auto-pause and pause permissions are owner settings.
* **One world, loaded as one thing** — a save taken from the fleet is one archive holding all
  hosted servers' saves, written at the same moment. Loading it puts the whole world back the
  same way; **Profile → Autosaves** lists the history, and **Control** starts each server on
  its own live save.
* **Routing and the body** — the manager is the only component that knows where each
  player's body is, so it is the one that tells every server whose body is elsewhere.
* **Requests and platforms** — one connector platform per planet, writable from either side.
  Request edits are recalculated from the real sources and written to the planet side; cargo
  moves as pod deltas and is verified by hub weight. A request resync does not touch cargo or
  layouts.

## How the fleet works

**Identity.** A server does not know which planet it is until the manager tells it. The node
pushes `set_instance(id)` at startup; the mod stores it. Mod settings are not read on a
headless server, which is why this is an RCON call and not a setting. The same push carries
`set_topology(structures)`, so every server knows every destination, who owns it, and what
kind it is.

**Surfaces.** Each server owns the surface named after its instance and any custom surfaces
the topology declares. `ensure_surfaces` creates them when nobody is connected. Nothing
destroys a surface on join — that was the old join-tick desync. The chunk sweep walks foreign
surfaces, skips chunks containing a character, and deletes in bounded batches.

**Bodies.** A character in a save is a body that server holds. The join rule (server.lua):

- a planet server: if the player's body belongs here, put them in it; otherwise move them to
  the planet's surface;
- the space server: a **remote viewer**, not a body. The player gets the remote controller
  (`defines.controllers.remote`), their body is queued by unit number, and it is destroyed only
  on a later window when nobody is connected. Destroying it inside the join handler desyncs.

The rule never changes a controller for a connected player from the server side. A controller
or character change applied over RCON is a world change the client never sees; that is how a
join desyncs.

**Connector platforms.** One connector platform per planet, not a copy of every fleet platform.
On the planet it is named `Space Platforms`; on the space server it is
`~[planet=<id>] <Planet> Hub`. Both are real, both are writable, and the manager mirrors an edit
from one onto the other. There is no whole-list mirror: a list that omits a platform created
between the read and the apply destroyed it. Only the hub and cargo bays may exist on a
connector; anything else a player builds is mined and refunded.

**Cargo and requests.** A pod leaving or arriving at a connector hub is a delta applied to the
other side, and the hub weight travels with it. Two groups are enforced by the mod:
`Incoming (Space to Planet)` is always `request_from = "platforms"`, and
`Outgoing (Planet to Space)` is always `request_from = "planet"` with `import_from` set to the
planet. `"all"` is rewritten, `max` is always nil, and the landing pad carries only the
Incoming group. A request edit is recalculated from the real platform/pad sources and written
to the other side; the request-only path deliberately leaves cargo and layouts alone. On a
conflict the planet side wins (equal Lamport clock, planet role).

**Transport.** Both directions use the generic `udp-net` library over localhost UDP:

- mod → manager: `helpers.send_udp` to the manager's listener on `8999`, one JSON
  event per datagram, `kind` names the event (`connector_state`, `connector_pod`,
  `connector_deleted`, `sync_probe`, research, map events). The library adds
  `origin`, `origin_epoch` and `seq`; push order must be identical on every peer —
  sort before iterating anything that pushes.
- manager → mod: `udp-net` request/reply to the instance's Lua UDP port
  (`--enable-lua-udp`, currently `rconPort + 100`). The connector's `calls` table is
  registered as RPC handlers; no custom console command is involved.
- The only remaining RCON path in a live node is the narrow `server-connector-bootstrap
  pause|unpause` command. A save can open tick-paused, where UDP cannot be read; the
  bootstrap clears that one state and is never used for data. The private converter
  keeps its own RCON because it is a temporary, local job.

**Connector ledger.** The manager keeps one SQLite database per profile at
`meta/ledger.db`. It has a cargo/request/layout table for each planet connector side,
with `(item, quality)` in every key. It stores absolute counts, event ids for
idempotency, and no freshness data. Every fleet save carries `ledger.db` and
`ledger.json`; loading an older archive restores that archive's ledger, so future
cargo cannot leak into a rewind. A load precheck checks every world save and the
ledger before it stops anything.

**Saves.** The active profile is the unit of recovery and progress. Live saves are
`/data/profile/<name>/saves/<instance>.zip`; the manager pauses the fleet, asks each server for
its own live save, bundles them into `autosave/`, verifies the bundle and unpauses. Stop and
restart never save on their own; save-and-stop saves first. A profile switch saves and stops
the fleet, then moves `/data/profile/active`. `original_save.zip` keeps the upload a converted
profile came from. Every deploy in this project's recent history took a bundle first.

## Decisions that cost us something to learn

- **No deletion of a planet's surfaces after a join.** It looked like cleanup; it desynced the
  join tick every time.
- **No body destruction in the join handler.** Same class of bug. Queue it, destroy it with
  nobody connected.
- **Space is a viewer.** A body on the space server duplicates the body on its planet. Remote
  controller, queued body, no inventory.
- **The chunk sweep is the tool, never `game.delete_surface`.** It walks foreign surfaces,
  skips chunks containing a character, and deletes in bounded batches. Nauvis is skipped and
  handled separately.
- **No whole-list platform mirror.** A platform created between the read and the apply was
  destroyed by a list that did not yet contain it. The connector mirror is per platform and
  event-driven.
- **Dry-run first.** Anything that removes a player's state starts in a mode that only logs.
- **One debug switch, not settings.** A constant in `control/debug.lua`; no runtime settings
  table to synchronise across peers.
- **Transport is UDP for runtime data.** The connector's calls and events use the
  `udp-net` library. The only live RCON exception is the bootstrap pause used on a save
  that opens tick-paused; the private converter keeps its own RCON.
- **Releases are two channels.** GitHub, for the manager to install; the mod portal, for a
  player's client. One without the other is a fleet nobody can join. `scripts/release.py`
  refuses when either token is missing. `udp-net` must be published first; the connector
  depends on it.
- **Docs live in the tree but not in git when they are for us.** Internal planning files use
  `.git/info/exclude`, never the tracked `.gitignore`. This README is the single project
  document; the old local `readme.md` was merged into it.

## Deploying it

This repository is a **git stack** in Dockhand: it clones it, builds the image from
`manager/` and runs `manager/compose.yaml`, which is the whole system — the manager plus the
node master that hosts every instance. The manager starts that master inside its own process
and reaches each instance's API over loopback HTTP, which is the only route between them.

The values a host has to state for itself live in the stack's environment, not in
`manager/compose.yaml`:

| Variable | Required | Note |
|---|---|---|
| `ADMIN_USER` | yes | The manager's own admin account |
| `ADMIN_PASS` | yes | Its password |
| `COOKIE_ENCRYPTION_KEY` | yes | Base64 signing key; must decode to 16, 24 or 32 bytes (`openssl rand -base64 32`). **One per deployment, never copied between stacks** — managers sharing it share sessions |
| `SERVERS_JSON` | yes | The core topology: a JSON array of `{id, name, address, kind}`. `api` is optional: the node master owns the API ports and the manager takes them at boot |
| `FMP_ROOT` | yes | Where the fleet's state lives. Compose mounts `${FMP_ROOT}/manager` as the manager state, `${FMP_ROOT}/data` as `/data` (the profiles), `${FMP_ROOT}/master-state`, `${FMP_ROOT}/cache`, and `${FMP_ROOT}` itself as `/fleet` |
| `PROFILE_ROOT` | no | `/data/profile`; where the active pointer and every profile live. Compose sets it |
| `FMP_BIND` | yes | The address the game ports bind — the one a Factorio client dials |
| `FMP_RCON_PASS` | yes | What every node starts its server with |
| `FMP_WEB_BIND` | yes | The address the interface is published on |
| `FMP_WEB_PORT` | no | `8090` |
| `COOKIE_SECURE` | no | `false` is what makes login stick over plain HTTP |
| `POLL_SECONDS` | no | `5` |

The Factorio build is **not** a deployment variable. It is chosen in **Profile → Advanced**
(Factorio Version), stored in the manager's state, and installed in the manager and every
hosted server. The image carries one bundled build only as the fallback until a version is
chosen.

`SERVERS_JSON` names each instance twice on purpose: **api** is where the manager reaches
it on this stack's network, and **address** is what a client dials
(`192.168.18.63:34200`). With `NODE_MASTER` set, the master allocates each hosted
instance's API port and the manager adopts it at boot, so the seed does not have to repeat
them. The address must be the **game port**: pointing a player at an RCON port produces a
prompt that reads correctly and a client that sits at "connecting" until it gives up, with
nothing logged anywhere.

An entry with `"external": true` is the exception: the manager does not host it, never
contacts it, and needs only its name and player-facing address. It exists so the in-game map
offers a button for it — a click connects the player to that address. Its surfaces, research,
saving and settings are its own machine's business.

## Operating notes

- Deployment host: `192.168.18.74` (`100.73.111.6`). Manager on `:8090`, Dockhand on `:8000`
  (env 1 `self`). Staging is the session host, `192.168.18.63`.
- Fleet container: `fmp_fleet`. Progress is `/data/profile/<name>/`; per-server runtime logs
  are `/data/profile/<name>/runtime/<instance>/factorio-current.log` (the game's stdout still
  reaches `docker logs`).
- Node HTTP call ports inside the container are allocated by the node master; this deployment
  uses `8081`–`8087`. Game port base: `34200`.
- Every deploy: take a save, stop, remove the old image, deploy through Dockhand (which builds
  from the commit), start, then verify a live probe. `up -d` alone does not rebuild.
- Log markers worth grepping: `[debug][<instance>]`, `platform appeared`, `platform
  disappeared`, `starter-pack requests on`, `surface created`, `removed native`, `silo <unit>`,
  `platform requests: recalculated`.

## Test baseline — 2026-11-05

This is the starting point for the current test cycle. It is the state after the restored world
was loaded with **13 mods** and the request-group sync fixes were deployed.

- Active profile at backup time: **`autosave45`**
- The same profile was later renamed **`main`** in the manager (`created_at` and
  `imported_from` unchanged); the backup and named archive still use `autosave45`.
- Live saves: `aquilo`, `blueprint-world`, `fulgora`, `gleba`, `nauvis`, `space`, `vulcanus`
- Named fleet save: **`test-baseline-2026-11-05`** (7 worlds + `fleet.json`)
- Mods: `ArtilleryShellStack 1.1.0`, `Delete-Chunk-Tool 1.0.3`, `FactorySearch 1.15.0`,
  `InfiniteOresAndOil 2.2.3`, `RateCalculator 3.4.2`, `WorkerRobotCargoSizeResearch 1.0.0`,
  `compressed-biter-squads 0.2.0`, `flib 0.17.2`, `migratus-orchestrus 1.1.0`,
  `mining-patch-planner 1.7.21`, `server-connector-mod 0.39.3`, `squeak-through-2 0.2.1`,
  `ups-fps 1.0.0`
- Manager image commit at backup time: `367c04d`
- Image: `factorio-fleet:local`
- Fleet was stopped for the archive, then restarted and left stopped for the UI review.
- The backup is the **pre-UI baseline**. Its connector is 0.39.3. The live profiles use
  connector **0.39.8**, which adds solo mode, tilde-prefixed generated names, the cargo/stack verification fix and the locked connector material provision;
  loading the baseline archive will therefore report a connector-version conflict. The backup
  directory remains the exact restore point for the pre-UI world.

Backup directory:

```
/config/local-test/factorio-manager-backups/2026-11-05-1905-autosave45-baseline/
```

It contains the full `/data/profile` archive (both `default` and `autosave45`), the full
`/opt/fsm-data` manager state (including the installed Factorio 2.1.24), the named save archive,
checksums, and a restore manifest. The fleet was stopped while the archives were taken so the
profile was quiescent. **Do not overwrite this directory**; it is the test baseline.

Full restore steps are in that directory's `MANIFEST.txt`. In short: restore `profile.tar.gz`
into `/data`, `manager-state.tar.gz` into `/opt`, deploy commit `367c04d`, keep `autosave45`
active, and start the fleet. Rename it to `main` after restore if you want the current name.

The UI redesign screenshots are in `manager/screenshots/ui-redesign-2026-11-05/`: login,
control stopped/working/no-profile, profiles, new-profile modal, delete challenge, profile
status and tabs, runtime gate/research/planets/platforms/players, logs, users and credentials.

## Layout

```
manager/            the manager, node master and the complete stack (see manager/README.md)
manager/compose.yaml  the whole stack: manager + node master, one process
FleetDocs/          Markdown docs and the generated documentation site
/data/profile/      world profiles (bind-mounted by compose from ${FMP_ROOT}/data)
```

The manager README describes the one process and its two halves; the node document describes
the instance API that the manager starts internally.

## License

See `manager/LICENSE.md` for the manager, which is a fork of
[OpenFactorioServerManager/factorio-server-manager](https://github.com/OpenFactorioServerManager/factorio-server-manager),
and `FleetDocs/content/node.md` for the node master.

**Landing-pad requests.** A change on a planet's cargo landing pad updates that planet's owned Incoming list. The manager mirrors the owner's list directly to the space connector's `Space to <planet>` group; it does not gate that on the two sides' Lamport clocks, which advance independently.

## Debug page

`/profile/<name>/debug` (admin, Multi Server only) has one entry: **Ledger**. **Check**
inspects `meta/ledger.db`, its schema and per-planet row counts, and reports which fleet
archives still have no ledger. **Rebuild** starts one copied save at a time, reads the
connector state through the same UDP API the live mirror uses, and kills each temporary
instance without saving. Check and Rebuild are disabled while any hosted instance is
running; the backend refuses them too. Generated connector platforms and request groups
use a leading `~` so they sort below player-created items.


**Material provision.** Generated connector hubs are kept at `providing_to_other_platforms = true` by the mod, checked every second. The value is visible in `connector_state`.
