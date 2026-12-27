# Interface

The interface is a React single-page application served by the manager. Every page except
the login page requires a session. Admin-only controls are hidden from `user` accounts, and
the API also enforces admin checks on those routes.

## Navigation

| Area | Purpose |
| --- | --- |
| **Control** | World status, start, manual save, save and stop, force stop, time since last save and host memory. |
| **Profile** | Profile list and the selected profile's tabs. |
| **Logs** | Ledger, manager and per-server log panes with filtering and pause. |
| **Runtime** | Live Multi fleet state: research, planets, platforms and players. Hidden for Single profiles. |

Admin accounts also see **User management** and **Credentials** in the account menu.

## Control

**Control** is the only start surface. It shows:

- active profile name and world status.
- **Start** when the active profile is stopped or crashed and the user is an admin.
- **Manual save**, **Save and stop** and **Force stop** while the world runs.
- time since the last save, counted from the session start or the last archive.
- a conversion state when the active profile is being converted.
- host memory total, used, available and percentage.

**Force stop** asks for confirmation first. It kills every server without saving.

## Profiles

**Profile** lists every world with type, active state, last played time, mod count and disk
size. Admins can create, rename and delete profiles. The active profile's tabs appear when
the profile is open.

### Status

Shows profile summary, active status, server or instance rows and expected state. A Single
profile has a **Convert to Multi Server** panel. Conversion is available while that Single
server is stopped. The new profile gets a numbered `_converted` name.

### Mods

Shows the shared fleet mod set, the mod portal browser, upload controls, **Download all
Mods**, and the read-only **Built-in Mods** table. See [Mods](mods.md).

### Server settings

Edits the canonical `server-settings.json` for the profile. The manager strips unsafe fleet
values before saving. The game's own autosave, auto-pause and pause permission are managed
by the manager for Multi profiles.

### Game settings

Edits the profile's `mod-settings.dat`. The fleet must be stopped before a change. The page
shows settings declared by the installed mods and uses the settings reference generated from
the manager's own Factorio install.

### Autosaves

Multi profiles only. Sets the manager save interval in minutes (`0` turns the schedule off)
and the number of scheduled bundles to keep. It lists world archives and opens archive
details, load, delete and audit actions. Manual, import and named archives are not rotated.
See [Saves](saves.md).

### Ledger

Multi profiles, admin only. Shows the ledger database path, size including WAL, schema, last
update, status and summary, per-planet counts, research levels, current research per planet
and connector cargo by planet with requested amounts and shortages. See
[Debug and Ledger](debug-ledger.md).

### Advanced

Admin-only fleet settings for the active profile:

- **Factorio version:** type a version, check whether the release exists, and apply it. The
  manager installs the build for itself and sends the version to every hosted instance.
- **Simulation speed:** set a speed per hosted instance. The current value comes from the
  running game or the stored speed for the profile.
- **Addresses and custom servers:** mark an instance internal or external, edit its client
  address, add or edit custom servers, set a research mode and edit surfaces.

### Debug

Admin-only. Contains the stopped-only **Debug mode** switch, Multi-only **Debug actions**
such as **Full connector sync**, and the Multi-only ledger **Check** and **Rebuild** panel.
See [Debug and Ledger](debug-ledger.md).

## Runtime

The Runtime pages open for Multi profiles when the fleet is fully running. They read live
state and are read-only.

| Page | Shows |
| --- | --- |
| **Research** | Current fleet research, progress and completed technologies. |
| **Planets** | Live state per server. |
| **Platforms** | Real platforms on the space server, with requests, hub contents and schedule when the build exposes it. |
| **Players** | Connected players, surface, body presence, inventory and armor. |

## Logs

The **Logs** page keeps three sources in one pane: **Ledger**, **Manager**, and one entry per
server. It refreshes every three seconds while unpaused, supports text filtering and line
wrapping, and offers a copy action. The ledger log opens even when the fleet is down.

## User management and credentials

**User management** is admin-only. It lists manager accounts, adds users with an `admin` or
`user` role, removes users and changes the signed-in account's password. The configured
`ADMIN_USER` account is authoritative and is restored on every start.

**Credentials** is admin-only. It stores one Factorio mod portal account for the fleet,
using either a username and password or an API token. The manager uses that account to
browse and install mods from the mod portal.
