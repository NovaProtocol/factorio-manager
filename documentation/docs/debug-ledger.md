# Debug and Ledger

## Debug mode

The **Debug** tab at `/profile/<name>/debug` is admin-only and exists for both profile types.
The **Debug mode** switch works only while every hosted server is stopped. Turning it on
enables the Server Manager Debug Mod in the profile's mod set. Turning it off disables it.

New profiles include the debug mod but leave it disabled. The switch pushes the changed mod
set to every node, so the next start loads or skips the debug mod.

The debug mod is the execution channel. It provides the `/debug` RCON commands and the
internal `multi-manager-debug-call` RPC. It does not hold fleet policy.

## Full connector sync

Multi profiles have a **Full connector sync** action on the Debug page. It is manager logic
that reconciles every planet's connector request groups, cargo and layout from the source
sides. The debug mod serves as the operator channel and preflight.

The action requires debug mode on and at least one hosted server running. Before it runs, the
manager sends a `probe ping` to the debug mod on each running node and logs a failed preflight.
A failed preflight does not stop the reconciliation.

## Ledger

The ledger is a SQLite database at:

```text
/data/profile/<profile>/meta/ledger.db
```

It belongs to Multi profiles only. A Single profile gets a conflict from the ledger routes.
SQLite runs in WAL mode. The database stores one cargo, request and layout table per planet
side, plus research levels and the synchronisation clocks.

The **Ledger** tab at `/profile/<name>/ledger` is admin-only and Multi-only. Its API is
`GET /api/profiles/{profile}/ledger`. It shows:

- path, main and WAL size, schema, last update, status and summary.
- per-planet cargo rows, cargo units, request rows, layout rows, revision and clocks.
- fleet research levels and each planet's current research.
- connector cargo for a package side, with item, quality, count, requested total and
  request section detail.
- archive coverage and archives without an embedded ledger.

A small `ledger.db` can still contain a complete ledger in `ledger.db-wal`. The page reports
the main file plus the WAL. A completed rebuild checkpoints the WAL into the main file.

The cargo detail route is `GET /api/profiles/{profile}/ledger/cargo?planet=<id>&side=planet|space`.

## Ledger check

**Check** validates the active ledger:

- the file exists and passes SQLite `PRAGMA integrity_check`.
- the schema value matches the manager's schema.
- every expected planet has a ledger row and cargo, request and layout tables.
- the database opens and per-planet counts can be read.
- every fleet archive contains `ledger.db`.

A valid active ledger with an archive missing a ledger returns status `warn` and lists the
archive. That is archive coverage, not an active ledger failure. A missing active database
or a failed integrity check returns `error`.

The check requires the profile to be stopped and is available only for Multi profiles. The
Debug page calls `POST /api/fleet/debug/ledger` with `{"action":"check"}`. The check list is
available at `GET /api/fleet/debug`.

## Ledger rebuild

**Rebuild** runs from the Debug page. It requires the profile to be stopped, a Multi
profile, debug mode on and no other rebuild in progress. The debug mod must be enabled so
the RCON probe can answer.

The rebuild sequence:

1. Preserves the old database as `meta/ledger.db.pre-rebuild`.
2. Creates a fresh database.
3. Starts one copied save at a time on the same node. The `space` save is read first with
   every expected planet, then each planet node copies its own save.
4. Waits for RCON, then sends the debug mod a generic `probe lua` request for the connector
   platform states, cargo and requests.
5. Kills the temporary instance without saving and removes the temporary save.
6. Applies the readings to the new database. Cargo uses the lower count of the two sides.
   Research level uses the highest level any planet reports.
7. Checkpoints the WAL and removes the backup on success.

If any step fails, the manager restores the old database. The temporary servers are always
killed without saving.

Progress is written to the ledger log and returned by:

- `POST /api/fleet/ledger/rebuild` to start a rebuild, or `POST /api/fleet/debug/ledger` with
  `{"action":"rebuild"}`.
- `GET /api/fleet/ledger/status` to poll `status` (`warn` while running, `ok` or `error`),
  `summary` and timestamped `details`.
- `GET /api/fleet/ledger/log` for the ledger log lines.

Example event lines:

```text
Rebuild requested.
Previous ledger preserved as ledger.db.pre-rebuild.
space: copying temporary save.
space: launching temporary server.
space: reading connector through the debug mod RCON.
space: connector answered over RCON.
space: temporary server stopped.
nauvis: ledger state applied.
Ledger checkpointed.
Rebuild complete.
```

The debug mod does not contain ledger code. It returns platform, cargo and request data
through the generic Lua probe. The manager owns the rebuild policy and the ledger schema.

## Ledger limits

The rebuild reads the connector through the debug mod over RCON. It can complete even while
the live connector identity or topology call is timing out over UDP. A successful rebuild
does not prove that live cargo mirroring works. Test the live path separately by checking
`identified:true` on the fleet board and a cargo pod change on both sides.
