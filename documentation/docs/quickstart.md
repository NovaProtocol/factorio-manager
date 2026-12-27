# Quick start

The complete deployment lives in `manager/`. It builds one image with the web interface, the
Go manager binary, the node master and a bundled Factorio build.

## Requirements

- A host with Docker and Docker Compose.
- A directory for persistent fleet state, mounted through `FMP_ROOT`.
- A network path that lets Factorio clients reach the game ports and the web interface.
- Outbound HTTPS access for the pinned mod releases. The image carries a fallback copy of
  the Server Connector mod and the converter mod.

## Start the stack

Export the required variables. Compose interpolation reads the shell, so this stack does
not use an `.env` file.

```bash
export ADMIN_USER=admin
export ADMIN_PASS='change-me'
export COOKIE_ENCRYPTION_KEY="$(head -c 32 /dev/urandom | base64)"
export SERVERS_JSON='[{"id":"nauvis","name":"Nauvis Server","address":"factorio.example:34200","kind":"planet"}]'
export FMP_ROOT=/srv/factorio
export FMP_BIND=0.0.0.0
export FMP_RCON_PASS='change-me-too'
export FMP_WEB_BIND=127.0.0.1
```

Start the stack:

```bash
docker compose -f manager/compose.yaml up -d --build
```

The example `SERVERS_JSON` has one entry. Set it to the full core topology for a normal
fleet. The [Configuration](configuration.md) page lists every variable and gives the full
topology shape. `SERVERS_JSON` seeds the manager once. After first start, the manager reads
instances from `/opt/fsm-data/servers.json`, and you edit the fleet from the interface.

## Open the interface

Open `http://127.0.0.1:8090` when `FMP_WEB_PORT` is unset, or the port you set. Sign in with
the configured `ADMIN_USER` and `ADMIN_PASS`.

The first page is **Control**. Follow these steps for a first world:

1. Open **Profile** and select **New profile**.
2. Choose **Import from save** or a generated world.
3. Choose **Multi Server** for the six-instance fleet or **Single Server** for one ordinary
   `nauvis` process.
4. Select the active profile and open **Control**.
5. Select **Start** to start the world.
6. Stop the world with **Save and stop**. A plain stop or restart does not write a save.

The manager installs the pinned Server Connector, UDP Net and Debug Mod releases into the
profile's mod set on start. The debug mod stays disabled until you enable debug mode on the
profile's Debug page.

## Next steps

- Check **Control** for world status, start and save actions, and host memory.
- Check **Profile** for Mods, Server settings, Game settings, Autosaves, Advanced and Debug.
- Check **Logs** for the manager, every server and the ledger log in one place.
- Check **Runtime** for research, planets, platforms and players while a Multi fleet runs.

See [Operations](operations.md) for deployment checks and troubleshooting.
