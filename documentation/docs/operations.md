# Operations

The deployment stack is `manager/compose.yaml` built from `manager/Dockerfile`. It runs one
container named `fmp_fleet` with one manager process. The manager starts the node master and
every Factorio instance.

## Deploy

1. Confirm the required environment variables for the target deployment.
2. Take a fleet archive before a risky change if a world is running.
3. Deploy from the repository commit with a fresh image build. `docker compose up -d` alone
   does not rebuild an image.
4. Check the web interface, the manager log and every server log.
5. Start the active profile from **Control** if it should run.

The manager serves only the interface and game traffic. It does not serve the docs site.
Docs build and publish through `.github/workflows/docs.yml` on GitHub Pages.

## Verify a running stack

Use the container log and the interface:

```bash
docker logs fmp_fleet --tail 200
docker logs fmp_fleet --since 10m | grep -E 'ledger rebuild:|connector:|platform|surface created'
docker exec fmp_fleet ps -eo pid,args | grep factorio
```

- The web page loads over the published port.
- **Control** shows the active profile and the world state.
- The fleet board shows every hosted instance running or stopped as expected.
- A running Multi fleet shows `identified:true` for every instance on the board.
- The per-instance game log is at
  `/data/profile/<profile>/runtime/<instance>/factorio-current.log`.

When every profile is stopped, only the manager process remains. No Factorio process should
be left running.

## Updating a fleet

- Factorio version: choose it in **Profile > Advanced**. The manager downloads the build for
  itself and tells each hosted instance to use it.
- Mod set: edit it on the **Mods** tab. A running server restarts to load the changed set.
- Game settings: stop the fleet first, then edit **Profile > Game settings**.
- Server settings: edit **Profile > Server settings**. The manager applies the canonical
  settings to each instance on start.
- Ledger: rebuild from **Profile > Debug** while the profile is stopped.
- Saves and archives: use **Profile > Autosaves**. Load checks the archive before it stops
  the running world.

## Troubleshooting

### A fleet server stays `identified:false`

A started server without connector identity logs `[unconfigured]`, and the board shows
`identified:false`. The connector does nothing until identity and topology arrive over UDP.

Check the manager log for UDP listener errors and the instance log for identity or topology
failures:

```bash
docker logs fmp_fleet --since 10m | grep -E 'unconfigured|identity|topology|lua udp'
```

An `identified:false` row with connector 0.41.3 is a real fault. Check that the connector mod
is installed and enabled, that the instance Lua UDP port is free, and that the node can send
UDP to the instance loopback port.

### The Ledger page shows WARN

The active ledger can be valid while an archive lacks an embedded ledger. Read the summary:

- `Ledger valid; 1 of 1 archive(s) still need a ledger` means the active ledger is fine.
  Repair or replace the old archive separately.
- `The active profile has no ledger database` means no rebuild has run yet.
- `The ledger database is invalid` means restore `ledger.db.pre-rebuild` or rebuild.

The Ledger size includes `ledger.db-wal`. A small main file can hold a full WAL. A finished
rebuild checkpoints the WAL into the main file.

### Rebuild does not start or fails

- A hosted server is running. Stop the profile first.
- Another rebuild is already running.
- Debug mode is off or the debug mod is not enabled in the profile mod set.
- The profile is Single. The ledger belongs to Multi profiles only.
- The rebuild failed and restored the previous database. Read the Debug event list and the
  ledger log for the exact stage.

The rebuild runs one temporary server at a time. It waits for RCON on each copied save with a
bounded retry loop. If a world never opens RCON, the rebuild fails and restores the old
ledger.

### A cargo pod change does not update the ledger

The live path needs successful connector identity and topology. Check `identified:true` on
the board first. A ledger rebuild is not a test of the live cargo path.

### An archive load is rejected

The load route checks `fleet.json`, every hosted instance's save, `ledger.db` and
`ledger.json` before it stops anything. An archive missing any of those fails in preflight.
Take a new archive after a successful rebuild.

If an archive has custom instances or surfaces that the current topology lacks, run **Apply
the archive's settings** first, then load.

### Ports and processes

- Web interface: host port `8090` by default, container port `80`.
- Game ports: `34200-34299/udp`.
- Node master: `8080/tcp` inside the container.
- Instance APIs: `8081` and up inside the container.
- RCON: `27100` and up inside the container.
- Connector Lua UDP: `27200` and up inside the container.
- Manager event listener: `8999/udp` inside the container.
