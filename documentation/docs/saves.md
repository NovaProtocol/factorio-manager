# Saves

## Live saves

Each instance has one live save at `saves/<instance>.zip`. A start loads that file. A plain stop
or restart does not write a save. **Save and stop** saves first, and the manager's own save and
autosave write every live save as one fleet archive.

## Fleet archives

For a Multi Server profile the manager owns saving:

1. Pause the fleet.
2. Ask every hosted instance to write its own live save.
3. Bundle the fleet facts, every world save and a ledger snapshot into one archive under
   `autosave/`.
4. Read the archive back to verify it.
5. Unpause the fleet.

The archive contains:

| Entry | Contents |
| --- | --- |
| `fleet.json` | Creation time, topology, Factorio version, mod set, bodies, settings, speeds, worlds and ledger checksum |
| `<instance>.zip` | Live save for each hosted instance |
| `ledger.db` | Snapshot of the active connector ledger |
| `ledger.json` | Schema, checksum, planets, cargo row count and request row count |
| `metadata.json` | Measurements and audit data when present |

The ledger snapshot runs after a WAL checkpoint and uses `VACUUM INTO`, so the archive's copy is
self-contained.

Saving requires every hosted instance to be running. If any instance is stopped, the save is
refused and the reason names the stopped instances.

## Schedule and retention

For a Multi Server profile, configure **Profile > Autosaves**:

- **Every (minutes, 0 is off)** sets the save interval.
- **Keep scheduled bundles** sets how many `auto-*` archives stay. The default effective value is
  `10`.
- Manual, import and named archives are not rotated.

A Single Server profile uses Factorio's own autosave settings. The manager fleet schedule does
nothing for a Single Server profile.

## Loading an archive

Loading an archive checks these entries before it stops anything:

- `fleet.json`.
- A save for every hosted instance in the current topology.
- `ledger.db` and `ledger.json`.

The load kills running instances without saving, writes the archive's saves to `saves/`, restores
the ledger, bodies and speeds, and starts the fleet on the restored saves. If the archive is
expected to exceed host RAM, the manager restores the files and leaves the fleet stopped.

**Use the settings and load** (or `POST /api/fleet/saves/{save}/settings`) restores an archive's
structure first: custom instances or surfaces, per-instance speeds, mod set, server and game
settings and Factorio build. Do this before loading an archive that needs a structure the current
profile no longer has.

## Auditing and cleaning

The manager can measure or clean an archive with its own Factorio install while the fleet is
stopped:

- **Measure** loads each world at normal speed and records RAM, peak memory and UPS in
  `metadata.json` without changing the worlds.
- **Clean** converts each world down to the surface it owns and writes a fresh `metadata.json`.

Both actions use isolated workspaces and do not touch live saves or the profile's mod set.

## Save safety

- A failed save cancels a profile switch.
- `original_save.zip` keeps the imported or generated source world.
- `saves/` is live state. `autosave/` is recovery and history.
- Loading stops the running fleet without saving, so take a manual save before a load.
- Keep the host disk free. Save verification fails if the archive is incomplete.
