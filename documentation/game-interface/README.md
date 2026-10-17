# How the node reaches the game — RCON, not stdin/stdout

**Short answer: RCON.** Both directions, for everything.

The node starts the Factorio instance as a child process and then talks to it over the game's
own RCON interface, on the node's `RCONPort` (27015 + index by default). The game says so
itself in its log:

```
Info RemoteCommandProcessor.cpp:119: Starting RCON interface at IP ADDR:({0.0.0.0:27100})
Info RemoteCommandProcessor.cpp:236: New RCON connection from IP ADDR:({127.0.0.1:39860})
```

That second line is the node connecting.

**stdout is used, but only for the log.** The node wires the process's stdout and stderr to two
places at once — the container's log, which is what `docker logs` reads, and a ring buffer the
manager tails for the log pages. No command is ever sent that way.

**stdin is not used at all.** The game reads it and the node never writes to it, which is why
the game's log shows `Got EOF on stdin; closing` whenever that pipe closes. It is not a channel
for anything.

## So how does an order reach the mod?

The mod loads a **console command**, not a script command:

```
commands.add_command("server-connector-call", …)
```

The node calls it over RCON, one JSON line:

```
/server-connector-call {"fn":"delete_surface_chunks","args":["vulcanus"]}
```

The command's handler looks `fn` up in the mod's interface table, calls it, and prints the
answer with `rcon.print(...)`, which reaches the RCON client — the node — and nobody else. That
is the whole interface: one name, one shape, one reply.

This is deliberately *not* `/c`, `/sc` or `/silent-command`. Those flag the save as cheated and
spam chat; a mod's own console command does neither.

## And the other direction — events?

The mod **cannot push**. It has no network and only runs when the game calls it. So an event it
cannot avoid seeing — a player looked at a surface, a research started — is written to a bounded
queue in `storage`, and the node **drains that queue over RCON** on its own loop. If you were
expecting "event → stdout → node", the real shape is "event → `storage` → node asks for it".

That is why everything here is a request, and why a mod alone can never drive anything: it can
only answer.

## Why this matters beyond tidiness

A world change made through a script on the server is **not replicated to clients**. A client
that was never told keeps what the server removed, and the game desyncs on the first tick it
notices — `Multiplayer desynchronisation: crc test (heuristic) failed` — the moment somebody
joins. So nothing that changes a world (creating surfaces, clearing them, moving the spawn,
converting a save) is allowed to run while anybody is connected; those paths all check, and are
re-armed when the last player leaves.
