# FactorioMultiServer — documentation

Three parts, one world:

| part | what it is | where |
|---|---|---|
| **manager** | the web app and the brain. Runs no Factorio, never opens an RCON connection. Calls node APIs and nothing else. | `../manager` |
| **node** | one per server, six of them. Owns its Factorio instance, talks to it over RCON, exposes an HTTP API. | `../node` |
| **mod** | `server-connector-mod`, in-game. Reaches into the game's components; holds no policy. | `../server-connector-mod` |

- [node-api/endpoints.md](node-api/endpoints.md) — every route the node serves, and what it does
- [manager-endpoints/endpoints.md](manager-endpoints/endpoints.md) — the fleet routes, and the inherited ones
- [game-interface/README.md](game-interface/README.md) — **RCON, not stdin/stdout**, and how the mod is reached
- [event-flows.md](event-flows.md) — every mod event, its gate and its manager/node round trip
- [platform-logistics/pod-events.md](platform-logistics/pod-events.md) — the planet ↔ platform cargo signal design

## The two rules everything else follows from

1. **The manager decides, the node drives, the mod acts.** The mod is a way into the game's
   components — one named surface cleared, one report read — and it holds no sequences. When a
   job needs steps, the node owns the steps.
2. **Nothing that changes a world runs while anybody is connected.** World changes made on the
   server are not replicated to clients, so a client keeps what the server removed and the game
   desyncs on the next tick. Conversions, surface creation and clearing all refuse while a
   player is connected, and are re-armed when the last one leaves.
