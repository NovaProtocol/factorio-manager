# Mods

## Shared mod set

Each profile owns one `mods.json` set and one `mods/` directory. Every instance in the profile
runs that set. The manager stores the set, pushes it to each node before start and keeps the node
in sync with what the manager holds.

The Mods page supports portal browsing, upload, enable and disable, update and delete. **Download
all Mods** writes one zip of the installed set. The manager can store one Factorio mod-portal
account for gated downloads.

## Built-in mods

The manager pins these releases and installs them into every profile:

| Mod name | Display name | Version |
| --- | --- | --- |
| `server-connector-mod` | Server Connector | `0.41.3` |
| `udp-net` | UDP Net | `1.0.1` |
| `multi-manager-debug` | Server Manager Debug Mod | `0.2.2` |

The manager also ships the internal converter mod `server-connector-converter` `0.1.2` in the
image. It is used only during a conversion and is never part of the profile's fleet set.

The Mods page ends with a read-only **Built-in Mods** table. The three built-in mods are removed
from the ordinary Mods table and shown there with their installed version and Factorio version.
Their versions are pinned, so the normal update control does not appear.

- Server Connector is required for routing, surfaces, shared research and connector platforms.
- Server Manager Debug Mod is required for the ledger rebuild and debug actions. The manager
  installs it disabled in a new profile until **Debug mode** is enabled on the Debug page.
- The connector and the debug mod are protected. The API rejects a delete for either one and
  rejects a toggle while any hosted server is running. They can be disabled through the API while
  the profile is stopped.
- The manager refreshes the pinned releases on start and falls back to the image's connector zip
  when GitHub cannot be reached.

## Server Connector and UDP Net

Server Connector handles player routing, surfaces, shared research, connector platforms, cargo
and request mirroring inside each game. UDP Net is its localhost request and reply transport. Both
are separate repositories with their own releases. A release must exist on GitHub for the manager
and on the Factorio mod portal for a player's client. A fleet with one and not the other runs a
mixed build.

## Mod Packs

Mod Packs are removed. There is no Mod Packs panel, no pack route and no pack storage. Existing
files on disk are ignored. **Download all Mods** produces one zip of the installed set and the
manager does not load it back as a pack.

## Debug mod commands

The Server Manager Debug Mod exposes one RCON operator command and one internal RPC bridge:

```text
/debug help
/debug ping
/debug tools
/debug probe <operation> [json]
/debug query <tool> [json]
```

The manager calls the hidden RPC command `multi-manager-debug-call` through the node `POST /call`
route. The ledger rebuild sends a generic `probe lua` request through that route. The mod does not
contain ledger or fleet policy.

## Update rules

- The manager owns the built-in mod releases and refreshes them on start. Use the upgrade path
  for ordinary mods and do not replace built-in mods with arbitrary uploads.
- File-changing operations require the profile to be stopped when the UI or API enforces it. A
  running server that receives a changed set restarts, because Factorio loads mods only at start.
- The shared set is one list for every server. A mod change applies to the whole fleet.
