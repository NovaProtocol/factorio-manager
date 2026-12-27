# FactorioMultiServer

FactorioMultiServer runs one Factorio Space Age world as a fleet of servers behind one
manager. The core fleet uses one server per planet (`nauvis`, `vulcanus`, `fulgora`, `gleba`
and `aquilo`) plus one server for `space`. Custom instances can join the same profile.

A player's body lives on one planet. Joining that server puts the player in the body.
Joining another server opens the game's remote view, where the player can look around and
place ghosts but cannot touch the world.

## Main pieces

| Piece | Location | Role |
| --- | --- | --- |
| Manager | `manager/` | Web interface, profiles, topology, bodies, shared research, mod set, fleet archives and the ledger. |
| Node master | `manager/src/node` | Instance layer compiled into the manager binary. Owns every Factorio process, port, RCON connection, file and health check, and serves one loopback HTTP API per instance. |
| Server Connector | `server-connector-mod/` | In-game routing, surfaces, shared research, connector platforms and cargo handling. Released separately. |
| Server Manager Debug Mod | `multi-manager-debug/` | Operator-only RCON channel for debug probes and ledger rebuilds. Released separately. |
| UDP Net | `udp-net/` | Localhost UDP request and reply transport used by the connector. Released separately. |

The manager owns fleet policy. The node master owns process state. The connector runs inside
each game. The manager never opens a game RCON connection itself. It calls the node master
over loopback HTTP, and the node talks to the game.

## Start here

| Question | Page |
| --- | --- |
| How do I start the stack and open the interface? | [Quick start](quickstart.md) |
| How are the pieces connected and where does state live? | [Architecture](architecture.md) |
| Which environment variables, ports and volumes does the stack use? | [Configuration](configuration.md) |
| How do profiles, saves, mods and archives work on disk? | [Profiles](profiles.md) |
| What does each interface page do? | [Interface](interface.md) |
| Which mods are built in and how is the mod set managed? | [Mods](mods.md) |
| How do saves, fleet archives and loading work? | [Saves](saves.md) |
| How do debug mode and ledger rebuild work? | [Debug and Ledger](debug-ledger.md) |
| How do the connector, UDP transport, RCON and platforms work? | [Transport and platforms](transport.md) |
| What are the manager and node HTTP routes? | [Manager API](manager-api.md) and [Node API](node-api.md) |
| How do I deploy, inspect and troubleshoot a running stack? | [Operations](operations.md) |
| How do I build and test the manager? | [Development](development.md) |

## Documentation build

This site is a MkDocs Material project under `documentation/`. Build it with:

```bash
python3 -m pip install -r documentation/requirements.txt
mkdocs build --strict -f documentation/mkdocs.yml
```

The deployment stack runs only the manager and its Factorio instances. The docs site is
built separately. The repository workflow `.github/workflows/docs.yml` publishes it to GitHub
Pages when the repository is public.
