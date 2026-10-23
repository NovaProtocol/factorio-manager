# How the node reaches the game — RCON in, UDP out

**Short answer: RCON into the game, localhost UDP out of it.** The split is deliberate: an
order is a request the manager makes, while what the game knows on its own is a push.

The node starts the Factorio instance as a child process. The game says so itself in its log:

```
Info RemoteCommandProcessor.cpp:119: Starting RCON interface at IP ADDR:({0.0.0.0:27100})
Info RemoteCommandProcessor.cpp:236: New RCON connection from IP ADDR:({127.0.0.1:39860})
```

That second line is the node connecting. The manager never opens RCON: every call goes
manager → node over HTTP → game over RCON.

**stdout is used, but only for the log.** The node wires the process's stdout and stderr to
two places at once — the container's log, which is what `docker logs` reads, and a ring buffer
the manager tails for the log pages. No command is ever sent that way.

**stdin is not used at all.** The game reads it and the node never writes to it, which is why
the game's log shows `Got EOF on stdin; closing` whenever that pipe closes. It is not a channel
for anything.

## Orders: manager → node → RCON

The mod loads a **console command**, not a script command:

```
commands.add_command("server-connector-call", …)
```

The node calls it over RCON, one JSON line:

```
/server-connector-call {"fn":"platform_hub_dump","args":[{"index":3,"cursor":0,"limit":60}]}
```

The command's handler looks `fn` up in the mod's interface table, calls it, and prints the
answer with `rcon.print(...)`, which reaches the RCON client — the node — and nobody else. That
is the whole interface: one name, one shape, one reply.

This is deliberately *not* `/c`, `/sc` or `/silent-command`. Those flag the save as cheated and
spam chat; a mod's own console command does neither.

## Events and state: the mod → manager over UDP

The mod pushes over **localhost UDP** (`helpers.send_udp`), which needs `--enable-lua-udp` on
the game; the node passes it per instance. The manager listens on port `8999`.

Every datagram is one flat object with a `kind`, `origin`, `origin_epoch` and `seq`:

| Kind | When | Contents |
|---|---|---|
| `platform_positions` | 10 Hz, space only | Every platform's state, location, connection and distance |
| `platform_meta` | 10 Hz, every server | Cheap platform metadata, copies included |
| `platform_hub_dump` | On a changed cargo hash, paged | Hub cargo and requests |
| `platform_audit` | Every 60 s | Raw item totals summed across platforms |
| `research` | When progress moved | Tech, delta, absolute progress, queue |
| `research_event` | On a research event | The event, tech and queue |
| `platform` | On a platform state change | One platform's state change |

An event the manager must not miss — a join, a surface change — is also written to a bounded
queue in `storage` and drained over RCON, because UDP can drop and the queue is the durable
copy. The manager's platform store is persisted (`platforms.json`), so the interface survives a
manager restart.

## Why this matters beyond tidiness

A world change made through a script on the server is **not replicated to clients**. A client
that was never told keeps what the server removed, and the game desyncs on the first tick it
notices — `Multiplayer desynchronisation: crc test (heuristic) failed` — the moment somebody
joins. So nothing that changes a world (creating surfaces, clearing them, moving the spawn,
converting a save, replacing a copy's requests) is allowed to run while anybody is connected;
those paths all check, and are re-armed when the last player leaves. Inventory writes are the
exception: the game replicates those.
