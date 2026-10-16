import client from "../client";

// The fleet. Nothing here is about one server: these are the calls that only make
// sense when you can see all six at once.
export default {
    list: async () => {
        const response = await client.get('/api/nodes');
        return response.data;
    },
    start: async (id, save) => {
        const response = await client.post(`/api/nodes/${id}/start`, {save: save || ""});
        return response.data;
    },
    stop: async id => {
        const response = await client.post(`/api/nodes/${id}/stop`);
        return response.data;
    },
    restart: async id => {
        const response = await client.post(`/api/nodes/${id}/restart`);
        return response.data;
    },
    setVersion: async (id, version) => {
        const response = await client.post(`/api/nodes/${id}/version`, {version});
        return response.data;
    },
    // Push the topology and the mod set now, rather than waiting for the next poll.
    sync: async () => {
        const response = await client.post('/api/fleet/sync');
        return response.data;
    },
    bundleURL: '/api/fleet/saves/bundle',
    restore: async file => {
        const response = await client.post('/api/fleet/saves/restore', file, {
            headers: {"Content-Type": "application/octet-stream"}
        });
        return response.data;
    },
    research: async () => {
        const response = await client.get('/api/research');
        return response.data;
    },
    players: async () => {
        const response = await client.get('/api/players');
        return response.data;
    },
    setBody: async (name, server) => {
        const response = await client.post(`/api/players/${encodeURIComponent(name)}/body`, {server});
        return response.data;
    }
}
