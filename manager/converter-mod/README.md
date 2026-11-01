# server-connector-converter (private)

The fleet's conversion engine. **Private**: it is never published and the manager installs it
only for a conversion, then removes it and puts `server-connector-mod` back.

The public mod does no conversion work. This one empties or deletes every surface a server
does not keep:

- **Deletable surfaces** (planets the conversion created, and mod surfaces such as
  `bpsb-lab-*`) are deleted. A planet is created again immediately, so the fleet still has
  every planet to look at; a surface with no planet behind it is only deleted.
- **A failed step is a log line.** The tick handler is wrapped, so an error mid-conversion
  leaves the job where it was and the next tick tries again instead of quitting the game
  with a half-cut world. The `-call` command refuses players: it deletes surfaces.
- **Non-deletable surfaces** (the native one, nauvis) have their entities destroyed 400 per
  tick, then every chunk deleted 512 per tick. Slow, bounded, and watchable.

It is noisy on purpose. Every phase, count and progress line goes to the game log with the
`[server-connector-converter]` prefix. No script command is used, so a converted save is not
marked as cheated.

## Handshake

At load, and again from `on_init` / `on_configuration_changed`:

```
[server-connector-converter] ready to convert (v0.1.1)
```

The manager waits for that line before calling the engine.

## Interface

`server-connector-converter-call` takes `{"fn": ..., "args": [...]}` and answers with JSON.
Also registered as the remote interface `server-connector-converter`.

| `fn` | Does |
|---|---|
| `start(keep)` | Plans the job and starts it. `keep` is the list of surface names to leave alone (normally the planet this server is for). |
| `status()` | Phase, step, current surface, entities destroyed/total/left, percent, chunks, elapsed ticks. |
| `surfaces()` | Every surface and which of them are platforms. |

The plan is decided from the surfaces present when `start` is called:

| Kind | What happens |
|---|---|
| deletable + has a planet | `delete_surface` this tick, `planet.create_surface()` the next |
| deletable, no planet | `delete_surface`, done |
| not deletable | strip: entities 400/tick, then all chunks 512/tick |

Platforms are never touched. The entity total is counted once at the start with
`count_entities_filtered`, so `percent` is destroyed/total for the strip targets.

## Building

```
python3 scripts/build.py     # -> server-connector-converter_0.1.1.zip
```

The manager needs that zip. It is not uploaded anywhere.

Connectors get a free 320-bay base grid, built at conversion time.
