import client from "../client";

// The fleet, as one thing. Nothing here names a server.
export default {
    start: async () => (await client.post('/api/fleet/start')).data,
    stop: async () => (await client.post('/api/fleet/stop')).data,
    kill: async () => (await client.post('/api/fleet/kill')).data,
    pause: async paused => (await client.post('/api/fleet/pause', {paused})).data,
    logs: async () => (await client.get('/api/fleet/logs')).data,
    takeSave: async name => (await client.post('/api/fleet/saves/take', {name})).data,
    // Saving is the manager's, not the game's: one moment of the world across six servers.
    saveStatus: async () => (await client.get('/api/fleet/save')).data,
    saveNow: async () => (await client.post('/api/fleet/save')).data,
    saveAndStop: async name => (await client.post('/api/fleet/save-and-stop', {name})).data,
    setSaveSchedule: async interval_minutes => (await client.put('/api/fleet/save/schedule', {interval_minutes})).data,
    // The simulation speed, per server: it is set inside each running game, so this is the one
    // control here that cannot be one value for the fleet.
    setSpeeds: async speeds => (await client.post('/api/fleet/speed', {speeds})).data
}
