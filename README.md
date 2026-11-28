# FactorioMultiServer

Run Space Age as **dedicated servers**, one per planet plus one for space, behind one manager.
The core instances are `nauvis`, `vulcanus`, `fulgora`, `gleba`, `aquilo` and `space`; custom
instances can be added to the same profile.

A player's body lives on one planet. Joining that server puts them in it; joining another puts
them into the game's remote view, so they can look and place ghosts but not touch the world.

## The parts

| Directory | What it is |
|---|---|
| `manager/` | The manager, node master and complete deployment stack. One Go binary starts one node master, which owns every Factorio subprocess. `compose.yaml`, the Dockerfile and the entrypoint all live here, so this directory deploys on its own. |
| `server-connector-mod/` | Inside each game: identity, routing, surfaces, shared research, connector platforms and platform cargo/requests. Released separately; installed by the manager. |
| `multi-manager-debug/` | Operator-only RCON debug mod. The manager enables it with the profile's Debug switch and uses its RCON Lua operation for the ledger rebuild. Released separately. |
| `udp-net/` | Generic localhost UDP transport used by the connector. Released separately. |
| `FleetDocs/` | Source and static site for the current architecture and operations. Untracked locally; rebuilt with `FleetDocs/rebuild.py`. |
| `temp/` | Scratch, reference archives and test notes. Never part of the deployment. |

**One process.** The manager binary starts the node master inside itself. The node master starts
each instance's API and Factorio process; the manager reaches those APIs over loopback HTTP. It
does not open an RCON connection itself. It does hold a Factorio install for conversion, archive
auditing and settings-reference generation, all in isolated workspaces.

## Profiles

Everything that belongs to a world lives under `/data/profile/<profile>/`:

```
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

`/data/profile/active` names the active profile. The manager is the only writer. A stop or
restart does not save; **Save and stop**, or the manager's own autosave, writes the live saves.

### Multi Server

`type: multi` runs the full six-instance fleet. It can import a save or create a fresh source
world; the manager runs `--create`, pre-creates every Space Age planet surface, and converts the
source into six live saves. A multi profile can be created from a solo profile with **Convert to
Multi Server**; the new profile is `<solo>_converted`, then `<solo>_converted1`.

### Single Server

`type: single` runs one process in the `nauvis` slot. It can import a save or create a new world;
the node creates `saves/nauvis.zip` on the first start. The connector runs in solo mode for
telemetry and speed control only. There is no fleet topology, runtime pages, autosave history or
Ledger page. The uploaded file is kept as `original_save.zip`.

## The interface

- **Control** — the only start surface: start, save, save and stop, force stop, fleet health and
  host memory.
- **Profile** — profile index, status, mods, server/game settings, autosaves, ledger (Multi,
  admin), advanced and debug (admin). The header selector activates a profile and navigates to
  its status page.
- **Logs** — manager and every server log in one reader.
- **Runtime** — live research (the shared bar, the fleet's levels per technology, and each
  planet's own bar), planets, platforms and players; unavailable for Solo and while the
  fleet is stopped.

### Built-in Mods

The Mods page ends with a read-only **Built-in Mods** table. Manager-owned mods are identified by
name, excluded from the ordinary mod list, and still installed and loaded normally. The current
built-ins are Server Connector, UDP Net and Server Manager Debug Mod. They have no enable switch,
compatibility check or delete button. The Server Connector can be disabled while stopped through
the API, but it cannot be removed.

**Mod Packs are removed.** The Mods page no longer creates, loads, downloads or edits packs, and
the manager has no pack routes or pack-list storage. **Download all Mods** still produces one zip
of the installed mods.

### Debug and Ledger

`/profile/<name>/debug` is admin-only and available on both profile types. The **Debug mode**
switch works only while the profile is stopped; when it is on, the manager enables the Server
Manager Debug Mod for that profile.

For Multi profiles the page also has:

- **Full connector sync** — manager-owned reconciliation; the debug mod is the RCON execution
  channel.
- **Ledger Check** — validates `meta/ledger.db`, its schema, every planet table and archive
  coverage.
- **Ledger Rebuild** — starts one copied save at a time, asks the debug mod over RCON for a
  platform/cargo/request dump, applies the result, and kills the temporary server without saving.
  Progress is shown as a timestamped event list. The old ledger is preserved as
  `ledger.db.pre-rebuild` until a successful finish.

The **Ledger** tab (`/profile/<name>/ledger`, Multi admin only) shows the database path, size,
schema, validity, per-planet cargo/request/layout rows and archive coverage. The database lives at
`meta/ledger.db`; SQLite WAL bytes are included in the displayed size, and a completed rebuild
checkpoints the WAL into the main file.

## Transport and current limitation

Live connector traffic is localhost UDP through `udp-net`:

- game → manager events on `127.0.0.1:8999`;
- manager → game calls to each instance's Lua UDP port;
- the node keeps one narrow RCON fallback, `server-connector-bootstrap pause|unpause`, for a save
  that opens tick-paused.

The **ledger rebuild** is different: it calls the Server Manager Debug Mod over RCON, using its
generic Lua probe, so a silent UDP connector socket cannot leave the rebuild stuck.

**Known staging issue:** after a fleet start, instances can remain `identified:false` because the
live `set_instance`/`set_topology` calls time out over UDP. Until that path is fixed, live
connector mirroring and cargo-pod mutation tests cannot be considered verified. The ledger rebuild
is not blocked by this because it reads the game through the debug mod.

## Saves

For a Multi profile the manager owns the save schedule. It pauses the fleet, asks each server for
its live save, writes one verified archive under `autosave/`, and unpauses. Archives include
`fleet.json` with the topology, build, mod set, settings, worlds and speeds, plus `ledger.db` and
`ledger.json`. Loading an archive restores the worlds and its ledger, preventing future cargo from
leaking into a rewind. A Solo profile keeps the game's own autosave settings.

## Deploying

The whole stack is `manager/compose.yaml`, built from `manager/Dockerfile` with the manager
directory as context. Dockhand clones the repository and runs that stack.

| Variable | Required | Note |
|---|---|---|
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

The Factorio build is chosen in **Profile → Advanced**, not in the stack environment. The image's
bundled build is only a fallback. An external instance has `external: true`; the manager never
starts, saves or contacts it and only publishes its map destination.

## Operating

- Deployment: `192.168.18.74` (`100.73.111.6`) on `:8090`; Dockhand env 1 `self`.
- Staging: `192.168.18.63`, stack `factorio-multiprocess`, manager on `:8090`, docs on `:8095`.
- Container: `fmp_fleet`; profiles under `/data/profile/`; logs under each profile's
  `runtime/<instance>/factorio-current.log`.
- Deploy with a fresh image build; `up -d` alone does not rebuild.
- Useful markers: `ledger rebuild:`, `[debug][<instance>]`, `connector:`, `platform`,
  `surface created`, `removed native`.

## Development checks

```bash
cd manager/src && go test ./...
cd manager && npm run build
cd FleetDocs && python3 build_site.py
```

The docs source bundle can be reconstructed with:

```bash
cd FleetDocs
python3 rebuild.py --check
python3 rebuild.py --out /tmp/fleet-rebuild --build
```

## Documentation

`FleetDocs/content/` is the current source of the architecture, operations, ledger/debug and API
notes; `FleetDocs/site/` is the generated site. The docs are local and untracked by this repository.

## License

The manager is a fork of
[OpenFactorioServerManager/factorio-server-manager](https://github.com/OpenFactorioServerManager/factorio-server-manager)
and is MIT-licensed under `manager/LICENSE.md`. Source files inherited from that project keep their
original copyright.
