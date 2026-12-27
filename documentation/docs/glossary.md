# Glossary

| Term | Meaning |
| --- | --- |
| Active profile | The profile named by `/data/profile/active`. It is the only profile that Control starts. |
| Body | A player character that lives in one planet save. Other servers show the player in remote view. |
| Built-in mod | A manager-pinned mod listed in the read-only Built-in Mods table and filtered from the ordinary mod list. |
| Connector platform | The one platform per planet that exists on both the planet save and the space save and mirrors cargo and requests. |
| Custom instance | A fleet instance created after first start. It can be internal (hosted by the node master) or external (relay destination only). |
| Debug mode | The stopped-only profile switch that enables or disables the Server Manager Debug Mod. |
| External instance | An instance the manager never starts, saves or contacts. It is published as a player relay destination. |
| Fleet archive | One zip file containing every live save, `fleet.json`, `ledger.db`, `ledger.json` and optional `metadata.json`. |
| Fleet save | A save action that pauses the fleet, writes every instance live save, builds and verifies one archive, and unpauses. |
| Instance | One Factorio server in the fleet: a planet, `space` or a custom instance. |
| Ledger | The Multi-only SQLite database at `meta/ledger.db` and its snapshot in fleet archives. |
| Live save | The file at `saves/<instance>.zip` that an instance loads on start. |
| Multi Server | A profile type that runs a fleet and uses shared research, fleet archives and the ledger. |
| Node | One instance API and its Factorio process. The node master hosts one node per hosted instance. |
| Node master | The instance layer compiled into the manager binary. It owns processes, ports, RCON, files and per-instance APIs. |
| Profile | The world state under `/data/profile/<name>/`: metadata, settings, mods, saves, archives, runtime files and ledger. |
| Server Connector | The in-game mod that maintains identity, surfaces, routing, research and connector platforms. |
| Server Manager Debug Mod | The operator-only RCON mod used for debug probes and ledger rebuilds. |
| Single Server | A profile type that runs one ordinary Factorio process in the `nauvis` slot. |
| UDP Net | The generic localhost UDP request and reply library used by the connector. |
| WAL | The SQLite write-ahead log file `ledger.db-wal`. It holds recent writes until a checkpoint. |
| Fleet archive coverage | The ledger check of whether each fleet archive contains an embedded ledger. |
