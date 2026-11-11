# Factorio Server Manager

### The manager for a Factorio world split across several servers.

This is a fork of [OpenFactorioServerManager/factorio-server-manager](https://github.com/OpenFactorioServerManager/factorio-server-manager)
that turns it into the manager of a **fleet**. The live dashboards, the companion mod
they ran on and the single local game server have been removed — see the CHANGELOG.

It is one of two parts:

| Part | Is |
|---|---|
| **manager** (this) | The interface, the brain, and the node master — one binary and one process. The topology, the shared tech tree, where each player's body is, the saves as one artefact, and the node master that owns every Factorio instance. |
| **server-connector-mod** | Runs inside each server, routes players between them, and reports what only Lua can see. |

**The manager and the node master are one process.** The manager binary starts the node
master before it opens its own API; the node master starts each instance's API and owns the
Factorio subprocesses. The manager's own handlers still have no game socket and never talk to
a running game — every question about a server is answered by that server's node master over
loopback HTTP. The node sends data calls to the connector over the generic `udp-net` library;
the only live RCON path is the narrow bootstrap pause used when a save opens tick-paused.

It does hold its own Factorio, and its own copy of the fleet's mods, for the jobs that belong
to the manager rather than to a server: converting a save into the fleet's format, auditing or
cleaning an archive, and running `--dump-data` to learn what the enabled mods declare. Each job
spawns its own game in a workspace of its own — its own mod copy and config — so none writes into
the manager's install or the live mod set. **None of them needs a running node**: the saves are
the manager's archives, the mod set is the manager's own file, and the work happens inside its
own container. A stopped node master makes those operations slower at worst, never impossible.
Only saving a live world, loading one back onto the fleet, and the per-server pages need the
node master's instances.

The interface is one shell with four sidebar groups — **Control**, **Profile**, **Logs** and
**Runtime**. Control is the world's start/stop/save surface; Profile holds the mods, server and
game settings, autosave history and advanced fleet controls; Logs shows the manager and every
server in one reading pane; Runtime shows the live overview, planets, platforms and research,
or a single "Server not running" panel while the fleet is down.

* **Servers** — every node at a glance with its health, version, players and tick,
  and the buttons to start, stop, restart or move one to another Factorio build.
* **Research** — one tech tree across the fleet. A split world gives every save its
  own copy of the tree, so this is where they are added back together: each planet's
  science is summed onto one shared bar and the result is pushed back to all of them,
  which is what stops two planets working on the same technology from losing one of
  the two contributions.
* **Profiles as one archive** — every progress file lives under `/data/profile/<name>/`:
  mods, config, server/game settings, live saves, autosave history and the conversion source.
  Switching the active profile switches all of it at once.
* **The manager owns saving** — the game's own autosave is forced off (`autosave_interval` is set to
  zero on every write) and the manager saves instead: pause all six, ask each for its own live
  save, wait for the writes, bundle them into `autosave/`, read it back to check it is whole,
  unpause. The interval and retention are the manager's, set under **Profile → Autosaves**,
  because six independent autosaves are six different moments of one world.
* **A stop writes nothing** — force stop and plain stop leave the last live save untouched.
  Save and stop saves the world first, then kills.
* **One world, loaded as one thing** — a bundle holds all six servers' saves written at the same
  moment; loading it writes each entry back to `saves/<instance>.zip` and starts the fleet.
* **Each server's own speed** — the simulation speed is set per server under
  **Profile → Advanced**: the manager keeps it and puts it back on the game at every start, so it
  survives a restart, a mod change or a load. A bundle carries the speeds its world was saved at.
* **Routing and the body** — the manager is the only component that knows where each
  player's body is, so it is the one that tells every server whose body is elsewhere.

## Features

* Control of the world: start, force stop, manual save, save and stop
* Profiles: import a world, create a new Solo world without an upload, generate a new Multi world, convert a Solo profile to Multi, switch (save and stop first), delete
* The profile's mods, server settings, game settings, autosave history and advanced controls
  (Factorio version, per-server speed, instances)
* A read-only Built-in Mods table for manager-pinned connector, UDP and debug mods
* An optional Debug page on both profile types, with a stopped-only debug-mode switch
* The manager log and every server log in one two-pane reader
* Runtime overview, planets, platforms and research, gated on the fleet being up
* Authentication for protecting against unauthorized users
* Two roles: `admin` has full management, `user` is read-only
* Sign the manager in to the Factorio mod portal with a password or a personal token,
  so gated mods can be downloaded for the whole fleet
* Available as a Docker container

#### Manage the fleet
![Factorio Server Manager Screenshot](screenshots/Screenshot_Controls.png)

#### Manage save files
![Factorio Server Manager Screenshot](screenshots/Screenshot_Saves.png)

## Roles

`admin` can do everything. `user` is read-only: the console, the mod list and the
help page, and no page that changes a server. The API enforces it — every handler that
changes something is wrapped in `RequireAdmin` — so hiding a control is presentation,
not the protection.

## Mod portal credentials

The manager can hold one Factorio mod portal account, signed in with a password or a
personal token. The token is what makes a gated mod download work, and it is stored
**once for the fleet**: a mod is added to the set with the URL the portal offers, and
every node fetches it for itself.

## Configuration

The manager's own settings come from flags, the environment, or `conf.json`, and the
Docker entrypoint rewrites `conf.json` from the environment on every start so a restart
re-applies the configured credentials.

| Variable | Required | Default | Note |
|---|---|---|---|
| `ADMIN_USER` | yes | — | Username of the manager's own admin account |
| `ADMIN_PASS` | yes | — | Password of that account |
| `COOKIE_ENCRYPTION_KEY` | yes | — | Base64 key signing the session cookie; must decode to 16, 24 or 32 bytes (`openssl rand -base64 32`). **Unique per deployment**: two managers sharing it accept each other's sessions, and two managers on one host with different keys are kept apart by a key-derived cookie name |
| `SERVERS_JSON` | yes | — | The core topology: a JSON array of `{id, name, address, kind}`. `api` is optional when `NODE_MASTER` is set |
| `NODE_MASTER` | no | — | The node master's URL (`http://127.0.0.1:8080`). The manager starts it in this process; hosted instances' API ports are taken from it, and an instance it knows is adopted on a restart |
| `COOKIE_SECURE` | no | `true` | Behind plain HTTP set `false`, or the browser discards the `Secure` cookie and login never sticks |
| `POLL_SECONDS` | no | `5` | How often every node is polled |
| `FSM_STATE_DIR` | no | `/opt/fsm-data` | Where the manager keeps its own state: its accounts, the platform snapshots (in the same SQLite database), the 24-hour item-icon cache, the mod set, the packs, the dial addresses, what each server opens on a load, the settings reference, and the selected Factorio builds |

`SERVERS_JSON` is where each instance's **api** (the node's address on the stack network)
and **address** (the one a *client* dials, e.g. `192.168.18.63:34200`) are stated. With a
node master, **api** is optional: the master owns the ports and the manager adopts them at
boot. The address must be the **game port**: pointing a player at an RCON port produces a
prompt that reads correctly and a client that sits at "connecting" until it gives up, with
nothing logged anywhere.

An instance marked `"external": true` is not hosted by this manager. It needs only `id`,
`name`, `address` and `kind`; it holds no `api`, and it is never polled, started, saved or
pushed to. The manager publishes it as one topology entry, which the mod turns into a button
on the in-game map — clicking it connects the player to that address. Surfaces, research,
editor mode and saving belong to the machine running it, so the manager stores none of them.

## Launching

```sh
docker compose up -d
```

or, against an existing installation:

```sh
ADMIN_USER=you ADMIN_PASS=... COOKIE_ENCRYPTION_KEY=... \
FMP_WEB_BIND=192.168.18.63 FMP_BIND=192.168.18.63 FMP_RCON_PASS=... \
FMP_ROOT=/where/the/state/lives \
SERVERS_JSON='[{"id":"nauvis","name":"Nauvis Server","address":"192.168.18.63:34200","kind":"planet"}]' \
docker compose up -d
```

The interface answers on port 80 inside the container, which the Compose file in this
directory publishes on `FMP_WEB_PORT` (8090 by default) bound to `FMP_WEB_BIND`.

## Container

The image is built from two stages: the SPA is compiled with webpack and served from
`./app/`, and the Go binary is built beside it. That binary contains both halves — the manager
and the node master package in `src/node`. One Factorio build is bundled into the image
as the fallback, because the manager's own jobs need a game — a conversion, an audit, a clean,
and the `--dump-data` run behind the settings reference — and each runs it in a workspace of
its own. The fleet's chosen version is downloaded into the manager's state on demand; the
bundled build is only what is used until one is chosen. It is never started as a server.

## Deploying it

This directory is the whole stack: `compose.yaml`, the image definition and the entrypoint
are all here. The manager starts the node master inside its own process, and that node master
hosts every Factorio instance. What follows is only what the stack needs:

```
ADMIN_USER=admin
ADMIN_PASS=...
COOKIE_ENCRYPTION_KEY=...
FMP_ROOT=/path/to/the/fleet/state
FMP_WEB_BIND=192.168.18.63
FMP_WEB_PORT=8090
NODE_MASTER=http://127.0.0.1:8080
SERVERS_JSON=[{"id":"nauvis","name":"Nauvis Server","address":"192.168.18.63:34200","kind":"planet"}, ...]
```

The core ids are also the node master's instance ids. The manager is the one that turns
them into a topology.

`FMP_WEB_BIND` and `FMP_WEB_PORT` are what the Compose file publishes the interface on.

## Contributing
1. Fork it!
2. Checkout the develop branch, only use that as a base: `git checkout develop`
2. Create your feature branch: `git checkout -b my-new-feature`
3. Commit your changes: `git commit -am 'Add some feature'`
4. Add your changes a in human readable way into CHANGELOG.md
4. Push to the branch: `git push origin my-new-feature`
5. Submit a pull request, with `develop` as base :D

## Authors

* **Mitch Roote** - [roote.ca](https://roote.ca)
* **[knoxfighter](https://github.com/knoxfighter)**
* **[Jannaahs](https://github.com/jannaahs)**

## Special Thanks
- **[All Contributions](https://github.com/OpenFactorioServerManager/factorio-server-manager/graphs/contributors)**
- **mickael9** for reverseengineering the factorio-save-file: https://forums.factorio.com/viewtopic.php?f=5&t=8568#

## License

This project is licensed under the MIT License - see the [LICENSE.md](LICENSE.md) file for details
