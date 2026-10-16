import client from "../client";

// The fleet, as one thing. Nothing here names a server.
export default {
    start: async () => (await client.post('/api/fleet/start')).data,
    stop: async () => (await client.post('/api/fleet/stop')).data,
    kill: async () => (await client.post('/api/fleet/kill')).data,
    pause: async paused => (await client.post('/api/fleet/pause', {paused})).data,
    logs: async () => (await client.get('/api/fleet/logs')).data,
    takeSave: async name => (await client.post('/api/fleet/saves/take', {name})).data
}
