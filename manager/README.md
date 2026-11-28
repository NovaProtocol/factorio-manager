# Factorio Server Manager

The manager for a Factorio world split across several servers. It is a fork of
[OpenFactorioServerManager/factorio-server-manager](https://github.com/OpenFactorioServerManager/factorio-server-manager)
that adds fleet topology, profiles, shared research, fleet archives and the Server Manager Debug
Mod channel.

This directory is the complete deployment: the manager, the node master and every Factorio
instance in one process, built from this directory by `compose.yaml`.

## Parts

| Part | Is |
|---|---|
| **manager** | Web interface and fleet policy: profiles, topology, bodies, shared research, mod set, fleet archives, ledger and debug actions. |
| **node master** | The instance layer compiled into the same binary. It owns each Factorio process, its ports, RCON connection, files and health, and exposes one HTTP API per instance on loopback. |
| **Server Connector** | Installed in each game. Routes players, maintains the profile's surfaces, shared research and connector platforms, and emits game facts over `udp-net`. |
| **Server Manager Debug Mod** | The operator RCON channel. The manager uses its generic `probe lua` operation for the ledger rebuild and exposes the profile's debug-mode switch. |

The manager has no game RCON connection. It calls the node master over loopback HTTP. The node
sends live connector calls over UDP; the only live RCON commands are the narrow connector
bootstrap pause/unpause and the debug mod's RCON bridge.

The manager also carries its own Factorio install for jobs that are not a running node:
conversion, archive auditing and the settings reference. Every such job runs in its own workspace
with its own mod and config copy, so it never writes into the live install or the active mod set.

## Features

- Control: start, save, save and stop, force stop, fleet health and host memory.
- Profiles: Multi or Solo; import, generate a new world, convert Solo to Multi, rename, switch and
  delete.
- Multi profiles: six core instances plus custom instances, per-server speeds, shared research,
  fleet archives, connector state and a Multi-only Ledger page.
- Shared research: one bar summed across the servers, and one fleet level per level-based
  technology, owned by the ledger (`ledger_research`). A level is the highest any server
  reports and every server below it is raised to it; nothing is ever lowered. Each planet
  researches whatever it likes and its current research is shown on the Ledger page but never
  written to another planet.
- Solo profiles: one `nauvis` process; connector in telemetry/speed mode, no fleet topology or
  runtime pages.
- Mods: shared fleet mod set, portal installs, built-in mods panel. Mod Packs are removed; use
  **Download all Mods** for a single bundle.
- Debug (admin): stopped-only Debug mode switch; Full connector sync; ledger Check and Rebuild
  with live progress.
- Ledger (admin, Multi): `/profile/<name>/ledger` shows the database path/size, per-planet rows and
  archive coverage.
- Authentication with `admin` and read-only `user` roles.
- Factorio mod-portal credentials stored once for the fleet.
- Docker image and Compose stack in this directory.

## Profiles and storage

A profile is the whole world under `/data/profile/<name>/`:

```
profile.json            metadata and profile type
config.ini              canonical Factorio config
server-settings.json    canonical server settings
map-gen-settings.json   settings for --create
mods/                   shared mods
saves/<instance>.zip    live saves
autosave/               manager fleet archives
original_save.zip       imported source
meta/                   ledger.db, bodies, speeds, schedule, reference
runtime/<instance>/     generated config/settings and save symlink
```

`/data/profile/active` selects the active profile. The manager is the only writer.

## Debug and ledger

`/profile/<name>/debug` is admin-only. The debug switch is available only while stopped. Multi
profiles get Full connector sync, ledger Check and ledger Rebuild.

The ledger is **Multi-only**. It is a SQLite database at `meta/ledger.db`, with cargo, request and
layout tables per planet side. Rebuild:

1. preserves the old database as `ledger.db.pre-rebuild`;
2. starts one copied save at a time (space first, then each planet);
3. sends the Server Manager Debug Mod an RCON `probe lua` request for platform cargo/requests;
4. applies the result, checkpoints WAL, and kills the temporary instance without saving.

Progress lines are returned through `/api/fleet/ledger/status` and shown on the Debug page. The
Ledger page exposes the current database and archive coverage. A finished fleet archive carries
its own `ledger.db` and `ledger.json`.

Live connector events are still UDP. A staging fleet can currently remain `identified:false`
when the UDP identity/topology call times out; that blocks live cargo-pod mirror verification even
though the RCON rebuild works.

## Configuration

The stack reads its deployment values from the environment. The main ones:

| Variable | Required | Note |
|---|---|---|
| `ADMIN_USER` / `ADMIN_PASS` | yes | Manager admin account |
| `COOKIE_ENCRYPTION_KEY` | yes | Base64 signing key; 16, 24 or 32 decoded bytes. Unique per deployment. |
| `SERVERS_JSON` | yes | Core topology `{id,name,address,kind}`; `api` optional with node master |
| `FMP_ROOT` | yes | Host root for manager state, profiles, master state, cache and instance installs |
| `FMP_BIND` / `FMP_RCON_PASS` | yes | Game bind address and RCON password |
| `FMP_WEB_BIND` / `FMP_WEB_PORT` | yes / no | Web bind address; port defaults to 8090 |
| `COOKIE_SECURE` | no | `false` for plain HTTP |
| `POLL_SECONDS` | no | Node poll interval, default 5 |

`NODE_MASTER=http://127.0.0.1:8080`, `PROFILE_ROOT=/data/profile` and the instance port bases are
set by `compose.yaml`. The manager's own state lives under `/opt/fsm-data`; profiles are mounted
from `${FMP_ROOT}/data`.

## Development

```bash
cd src
go test ./...
cd ..
npm run build
```

`Dockerfile` builds the SPA, the Go binary and the bundled Factorio fallback. `compose.yaml`
publishes the web port and the game port range, and mounts `${FMP_ROOT}/manager`,
`${FMP_ROOT}/data`, `${FMP_ROOT}/master-state` and `${FMP_ROOT}/cache`.

The current architecture and operations documentation lives in `../FleetDocs`.

## License

MIT; see `LICENSE.md`. This is a fork of the OpenFactorioServerManager project; inherited
copyrights remain with their original authors.
