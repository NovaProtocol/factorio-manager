# FactorioMultiServer

Space Age on dedicated servers: one per planet plus one for space, behind one manager. The core
instances are `nauvis`, `vulcanus`, `fulgora`, `gleba`, `aquilo` and `space`. Custom instances can
be added to the same profile.

A player's body lives on one planet. Joining that server puts them in it; joining another puts them
into the game's remote view, so they can look and place ghosts but not touch the world.

This replaces the single-server
[factorio-server-manager](https://github.com/NovaProtocol/factorio-server-manager), which is
archived.

## The parts

| Directory | What it is |
| --- | --- |
| `manager/` | The manager, node master and the deployment stack. One Go binary starts one node master, which owns every Factorio subprocess. `compose.yaml`, the Dockerfile and the entrypoint live here, so this directory deploys on its own. |
| `server-connector-mod/` | Inside each game: identity, routing, surfaces, shared research, connector platforms and platform cargo/requests. Released separately and installed by the manager. |
| `multi-manager-debug/` | Operator-only RCON debug mod. The profile's Debug switch enables it, and the ledger rebuild runs through it. Released separately. |
| `udp-net/` | Localhost UDP transport used by the connector. Released separately. |
| `FleetDocs/` | Architecture and operations notes, source and built site. Untracked locally, built with `FleetDocs/build_site.py`. |
| `temp/` | Scratch, reference archives and test notes. Never part of the deployment. |

The manager binary starts the node master inside itself. The node master starts each instance's API
and Factorio process, and the manager reaches those APIs over loopback HTTP. RCON belongs to the
node, which holds one connection per server. The manager's own Factorio install exists only to
convert worlds, audit archives and generate the settings reference, each in an isolated workspace.

## Profiles

A world lives under `/data/profile/<profile>/`:

```text
profile.json            name, creation time, type, build, import source
config.ini              Factorio config
server-settings.json    server settings
map-gen-settings.json   map generation for a new world
mods/                   one mod set shared by every instance in the profile
saves/<instance>.zip    live save for each instance
autosave/               manager-taken fleet archives
original_save.zip       an uploaded world before conversion
meta/                   ledger, bodies, speeds, schedule, loaded marker, settings reference
runtime/<instance>/     generated config, settings and save symlink
```

`/data/profile/active` names the active profile and the manager is the only writer. A stop or
restart does not save. **Save and stop**, or the manager's own autosave, writes the live saves.

### Multi server

`type: multi` runs the six-instance fleet. It imports a save or creates a fresh source world: the
manager runs `--create`, pre-creates every Space Age planet surface, and converts the source into
six live saves. **Convert to Multi Server** does the same from a solo profile, writing
`<solo>_converted`, then `<solo>_converted1`.

### Single server

`type: single` runs one process in the `nauvis` slot, from an upload or a generated world
(`saves/nauvis.zip` on first start). The connector runs in solo mode for telemetry and speed
control only, so there is no fleet topology, runtime page, autosave history or Ledger page. The
upload is kept as `original_save.zip`.

## The interface

- **Control** starts and stops the world: start, save, save and stop, force stop, fleet health and
  host memory.
- **Profile** holds the index, status, mods, settings, autosaves, ledger and advanced pages. The
  header selector activates a profile and opens its status page.
- **Logs** reads the manager and every server log in one place.
- **Runtime** shows research, planets, platforms and players while the fleet runs.

### Built-in mods

The Mods page ends with a read-only **Built-in Mods** table: Server Connector, UDP Net and Server
Manager Debug Mod. They are identified by name, kept out of the ordinary mod list, and still
installed and loaded normally. There is no enable switch, compatibility check or delete. The
connector can be disabled through the API while the profile is stopped, and never removed.

Mod packs are gone: no panel, no routes, no stored pack lists. **Download all Mods** still writes
one zip of the installed set.

### Debug and Ledger

`/profile/<name>/debug` is admin only and exists on both profile types. The **Debug mode** switch
works only while the profile is stopped, and turns the Server Manager Debug Mod on for that
profile.

Multi profiles also get **Full connector sync**, **Ledger Check** and **Ledger Rebuild**. The check
validates `meta/ledger.db`, its schema, every planet table and archive coverage. The rebuild starts
one copied save at a time, asks the debug mod over RCON for a platform/cargo/request dump, applies
it and kills the temporary server without saving. Progress is a timestamped event list, and the old
ledger stays as `ledger.db.pre-rebuild` until a run finishes clean.

The **Ledger** tab (`/profile/<name>/ledger`, Multi admin only) shows the database path, size,
schema, validity, per-planet cargo/request/layout rows and archive coverage. The size includes the
SQLite WAL, and a finished rebuild checkpoints it into the main file.

## Transport

Live connector traffic is localhost UDP through `udp-net`: game events reach the manager on
`127.0.0.1:8999`, and manager calls reach each instance's Lua UDP port. The node keeps one narrow
RCON fallback, `server-connector-bootstrap pause|unpause`, for a save that opens tick-paused. The
ledger rebuild uses RCON on purpose, so a silent UDP socket cannot leave it stuck.

Measured on staging 2026-11-28 with connector 0.41.2: all six instances reached `identified:true`
with five destinations within 15s of start, and a cargo-pod delta applied on the space server. An
`identified:false` row now means a real fault.

## Saves

For a Multi profile the manager owns the schedule. It pauses the fleet, asks each server for its
live save, writes one verified archive under `autosave/` and unpauses. The archive carries
`fleet.json` (topology, build, mod set, settings, worlds, speeds), `ledger.db` and `ledger.json`, so
loading it restores both the worlds and the cargo that was in transit. A Solo profile keeps the
game's own autosave settings.

## Deploying

The stack is `manager/compose.yaml`, built from `manager/Dockerfile` with the manager directory as
context. Dockhand clones the repository and runs that stack.

| Variable | Required | Note |
| --- | --- | --- |
| `ADMIN_USER` | yes | Manager admin username |
| `ADMIN_PASS` | yes | Manager admin password |
| `COOKIE_ENCRYPTION_KEY` | yes | Base64 session key; 16, 24 or 32 decoded bytes. Unique per deployment. |
| `SERVERS_JSON` | yes | Core instances: `{id, name, address, kind}`; `api` is optional with the node master |
| `FMP_ROOT` | yes | Host directory for manager state, profiles, cache, master state and fleet installs |
| `FMP_BIND` | yes | Address for game ports |
| `FMP_RCON_PASS` | yes | RCON password for every node |
| `FMP_WEB_BIND` | yes | Address for the web interface |
| `FMP_WEB_PORT` | no | `8090` |
| `COOKIE_SECURE` | no | `false` on plain HTTP |
| `POLL_SECONDS` | no | `5` |
| `MAP_SEED` | no | Seed for a generated world |

The Factorio build is chosen in **Profile → Advanced**, not in the stack environment. The image's
bundled build is only a fallback. An instance flagged `external: true` is a relay destination: the
manager never starts, saves or contacts it, and only publishes its map destination.

## Operating

- Deploy: Dockhand env 1 (`self`), manager on `:8090`, container `fmp_fleet`.
- Staging: a second host, stack `factorio-multiprocess`, manager on `:8090` and docs on `:8095`.
- State: profiles under `/data/profile/`, logs at `<profile>/runtime/<instance>/factorio-current.log`.
- Deploy with a fresh image build; `up -d` alone does not rebuild.
- Useful markers: `ledger rebuild:`, `[debug][<instance>]`, `connector:`, `platform`,
  `surface created`, `removed native`.

## Development checks

```bash
cd manager/src && go test ./...
cd manager && npm run build
cd FleetDocs && python3 build_site.py
```

The docs bundle can be rebuilt and checked:

```bash
cd FleetDocs
python3 rebuild.py --check
python3 rebuild.py --out /tmp/fleet-rebuild --build
```

## Documentation

`FleetDocs/content/` holds the architecture, operations, ledger, debug and API notes;
`FleetDocs/site/` is the built site. Both stay local and untracked here.

## License

The manager is a fork of
[OpenFactorioServerManager/factorio-server-manager](https://github.com/OpenFactorioServerManager/factorio-server-manager)
and is MIT-licensed under `manager/LICENSE.md`. Source files inherited from that project keep their
original copyright.
