# Configuration

The deployment reads its values from environment variables through Compose interpolation.
There is no `.env` file.

## Compose variables

| Variable | Required | Default | Purpose |
| --- | --- | --- | --- |
| `ADMIN_USER` | yes | none | Manager admin username. The manager re-applies this account on every start. |
| `ADMIN_PASS` | yes | none | Manager admin password. The manager resets this account to this value on every start. |
| `COOKIE_ENCRYPTION_KEY` | yes | none | Base64 session key. It must decode to 16, 24 or 32 bytes. Use a unique value per deployment. |
| `SERVERS_JSON` | yes | none | JSON list of fleet instances. Required, non-empty. See the shape below. |
| `FMP_ROOT` | yes | none | Host directory for manager state, profiles, cache, master state and instance installs. |
| `FMP_BIND` | yes | none | Host address for the UDP game port range `34200-34299`. |
| `FMP_RCON_PASS` | yes | none | RCON password passed to the node master for every instance. |
| `FMP_WEB_BIND` | yes | none | Host address for the web interface. |
| `FMP_WEB_PORT` | no | `8090` | Host port for the web interface. The container listens on port 80. |
| `COOKIE_SECURE` | no | `false` in Compose | Mark the session cookie `Secure`. Set to `true` behind TLS. The Compose stack defaults to `false` so login works over plain HTTP. The entrypoint alone defaults to `true`. |
| `POLL_SECONDS` | no | `5` | Manager poll interval in seconds. |
| `MAP_SEED` | no | `123456789` | Seed used when a new world is generated. |

The entrypoint rejects a missing required variable. It also rejects a `COOKIE_ENCRYPTION_KEY`
that is not valid base64 or does not decode to 16, 24 or 32 bytes.

## Fleet instance seed

`SERVERS_JSON` is the manager's first-start seed. Each entry has `id`, `name`, `address`,
`kind` and an optional `api`. The manager writes the list to
`/opt/fsm-data/servers.json` on first start. Later starts read `servers.json`, so changes to
the fleet go through the interface or the instance API.

The `api` field can be omitted while the embedded node master is present, because the master
knows each instance's local API address. An external instance uses `external: true` and an
`address` instead of an API. The manager never starts, saves or contacts an external
instance. It publishes the address as a relay destination only.

A full core seed has six entries. Each `kind` is `planet` except space, which is `space`:

```json
[
  {"id":"nauvis","name":"Nauvis Server","address":"factorio.example:34200","kind":"planet"},
  {"id":"vulcanus","name":"Vulcanus Server","address":"factorio.example:34201","kind":"planet"},
  {"id":"fulgora","name":"Fulgora Server","address":"factorio.example:34202","kind":"planet"},
  {"id":"gleba","name":"Gleba Server","address":"factorio.example:34203","kind":"planet"},
  {"id":"aquilo","name":"Aquilo Server","address":"factorio.example:34204","kind":"planet"},
  {"id":"space","name":"Space Platforms Server","address":"factorio.example:34205","kind":"space"}
]
```

Replace `factorio.example` with the host or address clients use to reach the game ports.

## Node master seed

Compose sets `INSTANCES_JSON` to the six core instances with fixed game, RCON and API ports.
The node master writes those records to `/opt/node-state/instances.json` on first start and
uses that file afterwards. Ports are allocated once and do not move.

| Variable | Compose value | Purpose |
| --- | --- | --- |
| `NODE_MASTER` | `http://127.0.0.1:8080` | Manager URL for the embedded node master. |
| `PROFILE_ROOT` | `/data/profile` | Profile root shared by manager and nodes. |
| `MASTER_ADDR` | `0.0.0.0:8080` | Node master listen address inside the container. |
| `GAME_PORT_BASE` | `34200` | First game UDP port. |
| `RCON_PORT_BASE` | `27100` | First RCON port. |
| `API_PORT_BASE` | `8081` | First instance API port. |
| `FACTORIO_CACHE` | `/cache` | Shared download cache. |
| `FLEET_ROOT` | `/fleet` | Per-instance Factorio installs. |
| `NODE_STATE_DIR` | `/opt/node-state` | Node master state directory. |
| `AUTOSTART` | `false` | The node master waits for a manager start request. |

Each instance starts with `--enable-lua-udp` on `rcon_port + 100`. The six core instances
therefore use Lua UDP ports `27200` to `27205`.

## Manager and node process settings

These settings apply when you run the binary directly instead of the Compose entrypoint.

| Variable | Default | Used by |
| --- | --- | --- |
| `FSM_CONF` | `./conf.json` | Manager config file path. |
| `FSM_STATE_DIR` | `./fsm-data` | Manager state directory. The entrypoint writes `/opt/fsm-data` into `conf.json`. |
| `FSM_SERVER_IP` | `0.0.0.0` | Manager listen address. |
| `FSM_PORT` | `80` | Manager listen port. |
| `FSM_MAX_UPLOAD` | `20` | Upload size limit in MB. |
| `FACTORIO_DIR` | `/opt/factorio` | Per-instance Factorio install root. |
| `FACTORIO_VERSION` | `stable` | Fallback install version when no selected build applies. |
| `LUA_UDP_PORT` | `8999` | Manager UDP listener for connector events. |
| `LOG_RING_LINES` | `2000` | Lines kept per server for the log view. |

`FACTORIO_VERSION` is not part of the Compose variables. The image carries a fallback
Factorio build, currently `2.1.22`. Choose the fleet version in **Profile > Advanced**. The
manager installs that version for itself and tells every hosted instance to use it.

## Ports

| Surface | Port | Exposure |
| --- | --- | --- |
| Web interface | host `${FMP_WEB_PORT:-8090}` to container `80` | Published on `${FMP_WEB_BIND}` |
| Game ports | `34200-34299/udp` | Published on `${FMP_BIND}` |
| Node master | `8080/tcp` | Not published. The manager reaches it inside the container. |
| Instance APIs | `8081-8086/tcp` and up for custom instances | Loopback inside the container |
| RCON | `27100-27105/tcp` and up | Not published by Compose |
| Connector Lua UDP | `27200-27205/udp` and up | Loopback inside the container |
| Manager event listener | `8999/udp` | Loopback inside the container |

Only the web interface and the game UDP range are published by `compose.yaml`.

## Volumes

| Host path | Container path | Contents |
| --- | --- | --- |
| `${FMP_ROOT}/manager` | `/opt/fsm-data` | Manager config, users, mod portal credentials, instance registry, builds and logs |
| `${FMP_ROOT}` | `/fleet` | Per-instance Factorio installs |
| `${FMP_ROOT}/data` | `/data` | `/data/profile` and the active pointer |
| `${FMP_ROOT}/master-state` | `/opt/node-state` | Node master instance records |
| `${FMP_ROOT}/cache` | `/cache` | Shared download cache |

## Authentication

The entrypoint writes `/opt/fsm-data/conf.json` on every start from the environment and sets
mode `600`. It also sets mode `600` on `factorio.auth` and `sqlite.db` when present.

The configured admin account is re-applied on every start. A password change or a role
change on that account does not survive a restart because the environment is authoritative.
Other accounts live in `/opt/fsm-data/sqlite.db` and are managed from **User management**.

The roles are `admin` and `user`. A route marked admin returns 403 to a `user` account.
The `user` role can read state but cannot change the world.

The session cookie is named after a hash of the cookie key. It lasts 12 hours, uses
`SameSite=Lax`, and carries the `Secure` flag unless `COOKIE_SECURE=false`.

## Docs site

The docs source lives in `documentation/` and builds with MkDocs Material. It is not part of
the deployment image or Compose stack. `.github/workflows/docs.yml` builds and deploys it to
GitHub Pages when the repository is public.
