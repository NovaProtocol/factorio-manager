# Changelog
All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/).

## [0.14.0] - TBD
### Added
- **Shared research levels, owned by the ledger.** `ledger.db` gains `ledger_research` (the highest level any planet reached, per level-based technology) and `ledger_research_planets` (what each planet is researching now). A finished research arrives as an event and is applied at once; every second each planet reports one technology on a rotation, which is the heal for a dropped datagram. The ledger raises a planet that is behind and never lowers one — a level is work a planet really produced. The Ledger page gains a **Research levels** panel and a **Research in progress** table. Additive: the schema is unchanged and an older archive still loads.
- **The research in progress is no longer synced.** Each planet researches whatever it likes; only the levels it has earned travel between them.
- **Built-in Mods panel.** The Mods page ends with a read-only table of the manager-pinned connector, UDP and Server Manager Debug mods: name, mod version and Factorio version, with no compatibility, enable or delete controls.
- **Ledger page for Multi Server profiles.** `/profile/<name>/ledger` shows the active ledger's database path, size, validity, per-planet cargo/request/layout counts, and fleet archive coverage. Solo profiles do not expose it.
- **Optional Debug page for both profile types.** `/profile/<name>/debug` now has a debug-mode switch, available only while the profile is stopped. Turning it off disables the debug mod in the actual server; turning it on enables it. Multi profiles also keep the Ledger tools and gain a manager-owned Full connector sync action.
- **Server Manager Debug Mod** is the display name now (portal slug remains `multi-manager-debug`, category internal). It gained generic prototype inspection for the 46 top-level classes and 260 prototype types exposed by the 2.1 prototype API, plus explicit Lua evaluation for future diagnostics. Project workflows such as Full connector sync stay in the manager.
- **Multi Server profiles can generate their own world.** The manager runs Factorio `--create` in its own install with the profile's mods, then sends that source through the existing converter. The converter pre-generates every Space Age planet surface, so a source containing only Nauvis still becomes a six-world fleet with empty surfaces on every planet
- **One-click Solo→Multi conversion.** The active, stopped Single Server profile gets a Convert to Multi Server action. It creates a new profile named `<solo>_converted`, then `_converted1`, `_converted2`, and so on; the source Solo profile is left untouched. The new profile is active and already has six live saves
- The conversion test seeded distinct chests on Nauvis, Vulcanus, Fulgora, Gleba and Aquilo; all five chests and their item stacks survived the Solo→Multi conversion
### Changed
- **A failed research read no longer wipes a node's cache.** One UDP timeout used to report no research at all, which made the manager skip that server on that poll and the fleet view flicker to zero. The last reading that succeeded is kept instead.
- Profile names allow underscores so the generated `_converted` suffix is valid. Existing names are unchanged
- **The profile dropdown now opens what it selects.** Changing the active profile navigates to that profile's status page; previously the page stayed on the old profile's URL until it was opened from `/profile`
- **Ledger rebuilds report progress.** The Debug page now shows a timestamped event list with the temporary server it launches, retry notices, connector answers, and cargo/request counts, instead of only a static "starting" message
- **Ledger rebuild reads use RCON.** The rebuild asks the Server Manager Debug Mod, through its RCON Lua operation, for the platform cargo and request snapshot instead of using the live UDP interface, so a silent UDP listener cannot hold the rebuild open
- Empty converted planets have no landing pad. Request sync and connector startup handle the empty-pad case without an exception; `/debug` remains usable on the converted worlds
### Removed
- **Mod Packs.** The Mods page no longer has a Mod Packs panel, creation, loading, download, edit or delete controls. The manager no longer exposes pack routes, stores a pack list, or copies pack files between profiles

## [0.13.0] - TBD
### Added
- **New Solo profiles can generate their own world.** "Make new save" creates a Single Server profile without an upload; the node generates `saves/nauvis.zip` with `--create` on the first start, using the profile's map settings and installed mods
- **Server Manager Debug Mod** is pinned alongside the connector. It is installed from its GitHub release and can be disabled while every server is stopped; neither required mod can be removed. The Mods page shows both as protected entries and disables their toggles while a hosted server is running
- The manager now draws the debug channel on startup, so a fresh deployment has the operator RCON entry point without a manual upload
### Changed
- **The manager is a self-contained stack.** `compose.yaml`, the image definition and the entrypoint live in `manager/`; the root-level deployment copies are gone. A stack can point at that directory alone
- The Server Connector is no longer toggle-blocked. It remains undeletable, but an operator may disable it while every server is stopped

## [0.12.0] - TBD
### Changed
- **Joins no longer consult a cross-server body.** The manager does not infer a body from telemetry or push a home on join; each server gives the player its own body on its own surface, and the space server gives the remote controller. The connector pin is 0.32.7, whose server strip is pinned to the top with no title bar
- **A player with no recorded body is parked on nauvis**, both in the mod's join rule and in the manager's joined event; on nauvis the mod creates a character if the save holds none. Loading an archive whose `bodies` is empty no longer clears the fleet's body map. The connector pin is 0.32.4, which never destroys or moves a character on join, creates one only on the body's home, and only stores a body pushed over RCON
- **A start or load clears the pause the save carries.** Fleet saves are taken with the world paused, so the pause is inside every instance save. Starting, loading or restarting now unpauses every running server; without it the worlds reported 60 UPS and ran nothing. The start and load also take an opening save, so the game's "time since last saved" begins at zero rather than at the last shutdown
- **The body map survives the manager.** It is written to `bodies.json` in the state directory after every change and reloaded at boot. A save copy only fills in a body nobody has recorded, and a remote viewer's character copy never claims one, so the servers' duplicate characters cannot move a body between planets
- **The topology applies while somebody is connected.** Destinations and the map buttons update immediately; creating or removing surfaces waits for the last player to leave. A server that restarts is given its own body's home rather than "no body"
- **A save archive carries the fleet it belongs to**, not only the worlds: every instance and its surfaces, the build, the mod set, the per-world speeds, the server and game settings, and a map from each entry to the world it restores (`fleet.json`). An internal custom instance's own newest save travels in a conversion too, unchanged, so loading the archive brings that world back
- **Loading an archive checks it against the current settings.** A custom world or surface in the save that the fleet no longer has is listed before loading, with the warning that loading anyway leaves it with nowhere to go and it stops being saved. `Use the settings and load` restores the structure, build and settings from the archive first
- **The manager serves its own mod archives to the nodes** over the stack network, so a new custom instance or a node that lost its files receives the whole set — including mods uploaded by hand, which have no portal address — instead of only the connector. Starting or restarting a server pushes the set first, and a node refuses to start when the set cannot be completed rather than opening a world with mods missing
- **The fleet's Factorio version is a setting, not a deployment variable.** Controls has a version field that checks a typed release as it changes (a tick when it exists, a cross when it does not), installs the build in the manager, stores it in the fleet's state, and asks every hosted server to install it. Starting a server sends that version, so the fleet cannot drift. `FACTORIO_VERSION` is gone from the stack environment and the node environment; the manager image carries one bundled build only as the fallback until a version is chosen
- **A conversion fails in a second when its game cannot start**, rather than waiting out the RCON timeout: the process is watched, and the error carries the end of the game's own log
- **A conversion instance actually starts again.** It wrote the converter archive as `server-connector-converter_0.1.0.zip` while the manager ships 0.1.1, and Factorio refuses a mod whose file name and version disagree — so every conversion, audit and clean waited ten minutes for an RCON connection that could never come. The name now comes from the archive's own `info.json`, the game's output is kept in the workspace, and a timeout says what the game logged
- **Conversion, audit and clean are the manager's alone.** They read the manager's own archives and mod set and run the manager's own game; none of them contacts a node. The one-time mod-set seed from a node is now best-effort rather than required, and the "stop the fleet first" guard reads the manager's own board, so a fleet whose containers are gone cannot block or slow the request
- **The settings reference is a fleet route** (`GET/POST /api/fleet/settings/reference`) with its own panel on the Game Settings page, so generating or refreshing it no longer names, selects or contacts a node. The `mod-settings.dat` it writes is handed only to servers the board says are reachable and stopped
- **The settings reference is taken by a spawned game in a workspace of its own**, the same shape as a conversion: a copy of the fleet's mods and a config that keeps the run's log, script output and `mod-settings.dat` there. Nothing lands in the manager's install or the live mod set, so generating or refreshing a reference no longer needs the fleet stopped
- **An external instance is a relay destination, not a managed server.** It needs only a name and the game address; the manager stores no surfaces, research, editor mode or speed for it, leaves it out of Controls and the save archive, and refuses to start, stop or set its speed. The topology it is advertised in carries only its name, address and kind, which is what makes the in-game map button connect a player to it. Creating one no longer requires inventing a surface, and making a hosted instance external drops the controls the manager held for it
- **The manager is now the manager of a fleet.** It runs no Factorio: no game binary, no saves directory, no local settings file and no RCON connection of its own. Every question about a server is asked of that server's node over HTTP, which is what keeps RCON in one place per server and lets the servers live on different machines from the interface
- Every page that is about one server is routed to the node that owns it: `/api/saves/list` reads nauvis's saves by asking nauvis, and the sidebar's server picker is what chooses which server that is. The pages themselves are unchanged
- The mod set belongs to the fleet rather than to one server's directory. Listing is open, changing it is admin only, and a node restarts itself to load a change — so "stop the server before changing mods" no longer applies, and the Mods page no longer disables its controls while a server runs
- A mod pack is a named copy of the fleet's set: creating one snapshots it, loading one makes it the set and distributes it, and downloading one streams the mods from a running server
- The shared research is summed rather than won. Each server's contribution since the manager last wrote to it is added to one bar, and the bar is pushed back to every server; a server that falls behind is pulled back up without losing what it produced
- Every server's save is bundled into one `.tar.gz` named by server, so a whole split world moves as a single artefact
- The console page sends its command over HTTP to the selected server rather than through the websocket, because the socket now carries every server's output into one room and a command has to name the server it is for
- `/c` is gone from every automatic path. Telling a server where a player's body is goes through the node's mod interface, so nothing the manager does on its own can mark a save as cheated

### Added
- A **Servers** page: every node with its health, version, players and tick, and the controls to start, stop, restart or move one to another Factorio build
- A **Research** page: the fleet's shared current research, its bar, each planet's own bar, and how much of the tree the fleet has.
- A server picker in the sidebar, so the per-server pages mean different servers
- `SERVERS_JSON`, the topology, and `POLL_SECONDS`

### Removed
- The local game server, and everything the manager did to it: `src/factorio/server.go`, its per-platform process handling, the local RCON client, the saves-directory helpers, the log tailer and the mod directory readers. Those belong to a node now
- `RCON_PASS` and `FACTORIO_VERSION` from the manager's environment: the manager has no game and no RCON connection to name
- `make sync-companion`-era build scaffolding that only existed for the local game server

## [0.11.0] - TBD
### Added
- A Game Speed panel on the Controls page: set the game's speed as a speed (1 = normal) or as a max UPS (0.5 = 30 UPS), Save applies it in game at once and the companion mod re-applies it after every save load. Only usable while the game is running, admin only. Each field owns its value while focused, the twin is solved on focus-out, and Save sends what was typed rather than what is displayed, so 1 max UPS stays 1 instead of 1.00002
- Every manager-to-game call is now a plain mod command. The UPS sampler used to ask the game with `/sc` (a script command, which permanently disables achievements for a save); the companion mod's `companion-tick` and `companion-speed` commands are plain commands and used instead
- The Server Status pill in the sidebar and on the Controls page reports the game's real update rate: the manager asks the game for its tick every 5 seconds and divides by wall time, so the pill reads `Running - 20.6 UPS`, and it goes to `Running - 0.0 UPS` when the game is paused
- The Saves list sorts by clicking a column header: name, last modified or size, and clicking the same header again reverses the order (size and date start with the biggest and newest first). The Factorio version column is deliberately not sortable, since its value arrives from a separate header read and rows would reorder under the cursor
- Credentials page under FSM Administration: sign in to the Factorio mod portal with a password or with a personal token, sign out, and see the account data the stored credentials reach (the account's bookmarked mods)
- Role-based access. `admin` keeps full access; `user` is read-only: console, mod list, dashboard and server status only, with no logs, settings, saves, users or credentials
- The Create User form can now create `user`-role accounts; it previously only ever created admins
- The Mods page reports the companion mod's pinned version, where the running copy came from, and fetches it on demand
- Three dashboard pages under Game replacing the single Dashboard: **Power**, **Production** and **Science**, each with a time-window picker (5s to 1000h, plus all time) and a graph of the 300 samples behind the game's own statistics graphs
- Power is shown in real units (kW/MW/GW) converted from the game's joules-per-tick, with both production and consumption
- The Power page opens on every planet's grid at once, and the Production page on every planet's output; clicking a row graphs that item, fluid or prototype

### Changed
- The dashboards keep their last report in memory for the life of the manager instead of expiring it after five seconds, so a page opens on the last known numbers — minutes, days or weeks old — and only says how old they are. Nothing is written to disk, and refreshes still happen behind the request every five seconds
- Removed the explanatory paragraphs under the dashboards, the console, the credentials page, the companion card and the game settings page. The panels show their data and their controls, nothing else
- The compose file can be pointed at an existing installation: `FSM_DATA_DIR` and `FACTORIO_DIR` say where the manager's state and the game's data live, so an upgrade keeps the users, saves, mods and server settings already there instead of starting empty. `FSM_WEB_BIND`, `FSM_WEB_PORT` and `FSM_GAME_PORT` move the published ports, so a second installation can sit beside the first
- The dashboards read the companion mod one report scope at a time, cached for 5 seconds and shared between viewers, instead of polling one large document every 20 seconds; a browser poll is never queued behind a running fetch — it is answered with the last data and refreshed on the next poll
- Time windows are a row of tabs like the settings pages, not a dropdown; graphs are Chart.js so bars can be hovered for a readout
- Every dashboard list has a filter box, and long tables scroll with a themed scrollbar instead of the browser default
- Science per minute counts only the packs the current research needs, and a second figure is measured from the research bar to show the effect of lab productivity
- The measured science figure survives a server pause: the mod keeps the last good reading with its game-time age, and the tile says when a number was held rather than freshly measured
- Graphs overlay production and consumption as two lines, with both numbers on hover
- `tailwind.config.js` lists `transparent` and `current` explicitly: `colors` replaces the palette, so `bg-transparent` was silently generating nothing
- The companion mod is no longer embedded in the manager binary. The manager installs the one version named by `CompanionVersion`, fetched from the companion repository's GitHub release (public, so no credential is needed), with the mod portal as a fallback when a credential is stored
- Removed `make sync-companion`, `scripts/sync-companion.sh` and the vendored `src/companion/mod/`; the `companion-mod` repository is now the only copy of the mod source
- Configuration environment variables are now uppercase and prefixed with FSM
- updated all dependencies - Thanks to @jannaahs and @knoxfighter
- removed CGO as dependency

### Removed
- The companion mod, and everything the manager did with it. It is no longer installed or pinned at startup, `CompanionVersion` and `src/companion/` are gone, `src/factorio/companion_report.go` is gone, and the Mods page no longer offers its card or its Fetch now action
- The three dashboard pages — **Power**, **Production** and **Science** — with their routes, the Game nav section, their screenshots and the `/companion/*` API endpoints behind them
- The **Game Speed** panel on the Controls page
- The live update rate in the Server Status pill, and the tick sampler that measured it. The pill reports Running or Stopped

### Security
- Nothing the manager sends the game on its own can stop achievements: it sends the game nothing at all. The console page passes text through as typed, so a script command typed there is the admin's own doing
- The login endpoint is rate limited per address and username: eight failed attempts inside five minutes answer `429` with a `Retry-After`, and a successful login clears the counter. It is the only unauthenticated endpoint, so it is the only throttled one
- The routes that change server state — stop, kill, remove save, create save — are `POST`, not `GET`, so a link or an `<img>` cannot trigger them; the session cookie states `SameSite=Lax` explicitly rather than relying on the browser default
- `conf.json` (admin and RCON passwords in clear) is `chmod 0600` on every start, and `factorio.auth` (the mod portal token) is written `0600`

### Fixed
- Every form in the interface saw its fields as empty when submitted — signing in, adding a user, storing a mod portal credential — because `Input` replaced react-hook-form's own `onChange`/`onBlur` with whatever the caller passed. It calls both now, and `InputPassword`, which leaned on that same override to pass the registration through as props, is fixed with it
- The status broadcast no longer remounts the page being viewed. The route guards in `App` and the sidebar's `Status` and `Link` were declared inside their parents, so every render created new component types and React unmounted the whole subtree: the five-second UPS broadcast refetched each page and discarded its state, so the saves list reloaded itself and lost its sort
- Adding a user whose name already exists is refused with `400` and "User <name> already exists" instead of quietly creating a second account, and startup warns when the database already holds duplicate names — the username's unique index cannot be created while they are there
- `go vet` is clean: `lockfile.NewLock` returns a pointer instead of copying a mutex, and the three save/version readers no longer shadow the `io.ReaderFrom` contract with a mismatched signature
- Removed the unused `fuse.js` dependency; the lockfile is back in sync with `package.json`
- Every compose file caps the container log at 10 MB × 3 files and carries a healthcheck, instead of leaving the docker log unbounded
- `docker/docker-compose.yaml` and `docker-compose.simple.yaml` now build this repository. They used to pull `ofsm/ofsm:latest`, which is upstream and has none of the features in this changelog

## [0.10.1] - 2021-03-09
### Fixed
- Single admin user can no longer be deleted (so there is always a user)
- fixed incompatibility to glibc 2.32 by linking dynamic on linux
- Moved from alpine to ubuntu docker image base, to prevent factorio not running correctly

## [0.10.0] - 2021-02-10
### Added
- Config files can be defined with absolute paths. - Thanks to @FoxAmes
- Support for >= 1.1.14 factorio saves - Thanks to @knoxfighter
- Setting in `info.json` to allow usage without ssl/tls - Thanks to @knoxfighter

### Changed
- Rework of the authentication, to have a bit more security. - Thanks to @knoxfighter
- Changed from leveldb to sqlite3 as backend database. - Thanks to @knoxfighter
- generate new random passwords, if no exist, or if they are "factorio". - Thanks to @knoxfighter
- Use "OpenFactorioServerManager" instead of "mroote" as go package name. - Thanks to @mroote
- Disable mods-page, while server is running - Thanks to @knoxfighter
- Renamed GO-package from `mroote` to `OpenFactorioServerManager` to match git repo - Thanks to @mroote

### Fixed
- old factorio versions depended by mods always shown as compatible - Thanks to @knoxfighter
- Crosscompilation with mingw-w64 on linux. (Broke with sqlite3) - Thanks to @knoxfighter
- Crash on async writing to websocket room array. - Thanks to @knoxfighter

## [0.9.0] - 2021-01-07
### Added
- Autostart factorio, when starting the server-manager - Thanks to @Psychomantis71

### Changed
- Complete rework of the UI - Thanks to @jannaahs
- Backend is refactored and improved - Thanks to @knoxfighter and @jannaahs
- Rework of the docker image, so it allows easy updating of factorio - Thanks to @ita-sammann

### Fixed
- Console page is now working correctly - Thanks to @jannaahs
- Mod Search fixed by new implementation, which does not rely on the search endpoint of the mod portal - Thanks to @jannaahs
- Listen on port 80, previously port 8080 was used. Can be changed with `--port <port>`
- Update version numbers in Docker containers

## [0.8.2] - 2020-01-08
Many bugfixes and a few small features in this release.
- Adds a flag for a custom glibc version, required on some distros such as CentOS
- bugfixes with file handling
- UI fixes and improvements
- CI bug fixes and build improvements
- and more bugfixes

Special thanks to @knoxfighter for all the contributions.

### Added
- Support for 0.17 server-adminlist.json
- Support for custom glibc location (RHEL/CENTOS)

### Changed
- Use bootstrap-fileinputs for savefile upload
- Login-Page uses bootstrap 4

### Fixed
- Login Page Design
- Sweetalert2 API changes
- allow_commands not misinterpreted as boolean anymore
- Fixed some filepaths on windows
- Fixed hardcoded Settings Path
- Fixed Upgrading, Removing Mods on Windows results in error

## [0.8.1] - 2019-03-01
### Fixed
- Fixed redirect, when not logged in
- Fixed login page completely white

## [0.8.0] - 2019-02-27
This release contains many bug fixes and features. Thanks to @knoxfighter @sean-callahan for the contributions!
- Fixes error in Factorio 0.17 saves
- Refactors and various bug fixes

## [0.7.5] - 2018-08-08
## Fixed
- fixes crash when mods have no basemodversion defined

## [0.7.4] - 2018-08-04
- Ability to auto download mods used in a save file courtesy @knoxfighter
- Fix bug in mod logging courtesy @c0nnex

## [0.7.3] - 2018-06-02
- Fixes fields in the settings dialog unable to be set to false. Courtesy @winadam.
- Various bugfixes in the mod settings page regarding version compatability. Courtesy @knoxfighter.

## [0.7.2] - 2018-05-02
### Fixed
- Fixes an error when searching in the mod portal.

## [0.7.1] - 2018-02-11
### Fixed
- Fixes an error in the configuration form where some fields were not editable.

## [0.7.0] - 2018-01-21
- Rewritten mods section now supporting installing mods directly from the Factorio mod portal and many other features courtesy @knoxfighter
- Various bug fixes

## [0.6.1] - 2017-12-22
- Adds the ability to specify the IP address for the Factorio game server to bind too.
- Updates the --rcon-password flag
- Small fixes

## [0.6.0] - 2017-01-25
This release adds a console feature using rcon to send commands and chat from the management interface.

## [0.5.2] - 2016-11-01
This release moves the server-settings.json config file. It will now save the file in the factorio/config directory.

## [0.5.1] - 2016-10-31
- Fixed bug where server-settings.json file is overwritten with default settings
- Started adding UI for editing the server-settings.json file

## [0.5.0] - 2016-10-11
- This release adds beta support for Windows users.
- Various updates for Factorio 0.14 are also included.

## [0.4.3] - 2016-09-15
This release has some small bug fixes in order to support Factorio server 0.14.
- Made the --latency-ms optional as it is removed in version 0.14
- Improved some error handling messages when starting the server.

## [0.4.2] - 2016-07-13
This release fixes a bug with Factorio 0.13 where the full path for save files must be specified when launching the server.

## [0.4.1] - 2016-05-15
This release fixes a bug where the UI reports an error when the Factorio Server was successfully started.

## [0.4.0] - 2016-05-15
### New features
- Abillity to create modpacks for easy distribution of mods
- Multiple users are now supported, create and delete users in the settings menu

### Features
- Allows control of the Factorio Server, starting and stopping the Factorio binary.
- Allows the management of save files, upload, download and delete saves.
- Manage installed mods, upload new ones, delete uneeded mods. Enable or disable individual mods.
- Allow viewing of the server logs and current configuration.
- Authentication for protecting against unauthorized users
- Available as a Docker container
- Abillity to create modpacks for easy distribution of mods
- Multiple users are now supported, create and delete users in the settings menu

## [0.3.1] - 2016-05-03
### Fixed
Fixes bug in #24 where Docker container cannot find conf.json file.

## [0.3.0] - 2016-05-01
### New features
- This release adds an authentication feature in Factorio Server Manager.
- Now able to be installed as a Docker container.
- Admin user credentials are configured in the conf.json file included in the release zip file.

### Features
- Allows control of the Factorio Server, starting and stopping the Factorio binary.
- Allows the management of save files, upload, download and delete saves.
- Manage installed mods, upload new ones, delete uneeded mods. Enable or disable individual mods.
- Allow viewing of the server logs and current configuration.
- Authentication for protecting against unauthorized users
- Available as a Docker container

## [0.2.0] - 2016-04-27
This release adds the ability to control the Factorio server. Allows stopping and starting of the server binary with advanced options.

### Features
- Allows control of the Factorio Server, starting and stopping the Factorio binary.
- Allows the management of save files, upload, download and delete saves.
- Manage installed mods, upload new ones, delete uneeded mods. Enable or disable individual mods.
- Allow viewing of the server logs and current configuration.

## [0.1.0] - 2016-04-25
First release of Factorio Server Manager

### Features
- Managing save files, create, download, delete saves
- Managing installed mods
- Factorio log tailing
- Factorio server configuration viewing
