# Profiles

A profile is one complete world with its settings, mods, saves, runtime files and ledger.
The manager keeps every profile under `/data/profile/<name>/`. The file
`/data/profile/active` names the active profile. The manager is the only writer of that
pointer.

## On disk

```text
/data/profile/<profile>/
  profile.json            name, created_at, format, type, factorio_version, imported_from
  config.ini              canonical Factorio config
  server-settings.json    canonical server settings
  map-gen-settings.json   settings for a generated world
  mods.json               fleet mod set manifest
  mods/                   one mod set shared by every instance
  saves/<instance>.zip    live save for each instance
  autosave/               manager fleet archives
  original_save.zip       uploaded or generated source save
  meta/
    ledger.db             connector ledger for Multi profiles
    bodies.json           player body locations
    speeds.json           per-instance simulation speeds
    expected.json         expected server state
    save-schedule.json    autosave interval, retention and last save time
    loaded                last loaded archive marker
    platforms.json        platform store
  runtime/<instance>/     generated config, settings, log and saves symlink
```

The manager also keeps per-instance Factorio installs under `/fleet/<instance>/`. The node
master records ports in `/opt/node-state/instances.json`. The manager records its own users,
credentials and instance registry in `/opt/fsm-data/`.

## Profile types

### Multi Server

`type: multi` runs the core six instances plus any custom instances.

- The manager imports a save or generates a source world, pre-creates the Space Age planet
  surfaces with its own Factorio install, and cuts the world into one live save per hosted
  instance.
- Custom instances can be internal or external. An internal instance is provisioned by the
  node master with its own ports and install. An external instance is a relay destination
  only.
- Shared research, fleet archives, the connector ledger and the Ledger page are available.
- The manager owns the save schedule and turns off the game's own autosave.

### Single Server

`type: single` runs one ordinary Factorio process in the `nauvis` slot.

- An imported save is placed directly at `saves/nauvis.zip`. A generated world is created by
  the server on first start.
- Server Connector runs in solo mode for telemetry and speed control. There is no fleet
  topology, no connector platform mirror and no shared research.
- The game's own autosave settings apply. The manager save schedule and fleet archives are
  not used.
- The Runtime pages, Autosaves tab and Ledger page are hidden. Ledger API calls return a
  conflict for a Single profile.

## Create, import and convert

| Action | Result |
| --- | --- |
| **New profile > Import from save** | Uploads a save, keeps it as `original_save.zip`, and creates a Multi or Single profile. A Multi profile converts the world into one live save per instance. |
| **New profile > New world** | Creates an empty profile name. A Single profile generates its save on first start. A Multi profile generates a source world with the manager's Factorio install and converts it immediately. |
| **Convert to Multi Server** | Runs from a Single profile's Status page while the server is stopped. It creates `<source>_converted`, then `<source>_converted1`, `<source>_converted2` and so on. The source Single profile is left untouched. |

Profile names use lowercase letters, digits, hyphens and underscores, with a maximum length
of 63 characters. Creating, importing or converting a profile requires the fleet to be
stopped. The new profile becomes active.

Settings and the mod set carry over from the previously active profile when the manager
creates a new profile.

## Active profile and switching

The header selector shows the active profile and switches it. Opening an inactive profile
from the profile list or the header asks to save and stop the running world first. A failed
save cancels the switch.

The selected profile is the only one that **Control** can start. The manager resets runtime
state, canonical settings and connector state when the active profile changes.

While a profile is converting, the manager locks conversion-sensitive routes. **Control**
shows the conversion state and disables start and save until the conversion finishes.

## Start, save and stop

- **Start** starts every hosted instance of the active profile from its live save.
- A plain stop or restart does not write a save.
- **Manual save** on Control writes one fleet archive in a Multi profile and keeps the world
  running.
- **Save and stop** writes the world first, then stops every instance.
- **Force stop** kills every instance without saving.
- The manager's schedule writes Multi fleet archives on its own timer. See [Saves](saves.md).

## Rename and delete

Rename changes the profile directory name and updates `profile.json` and the active pointer.
The fleet must be stopped before renaming the active profile.

Delete requires an eight-digit code issued by the server. The code expires after 10 minutes.
Deleting the active profile requires the fleet to be stopped and clears the active pointer,
which leaves the manager with no selected profile. Deleting an inactive profile removes its
saves, archives, mods, settings and runtime files.

## Fleet instances

The manager manages instances from **Profile > Advanced** under the address and custom
server sections.

- A custom internal server gets a name, a research mode (`none`, `copy` or `all`), an editor
  switch and an optional list of surfaces. The node master provisions its directory, ports
  and API.
- A custom external server has a name and `ip:port` address. The manager publishes the
  destination but does not manage its game state.
- A planet instance owns its planet surface by default. A custom instance can own extra
  surfaces through the surface editor.

The research mode `sync` belongs to the core fleet only. A custom instance cannot be a source
for shared research.
