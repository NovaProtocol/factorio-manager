import client from "../client";

export default {
    // One copy for the fleet. A server that is down during an edit is brought into line
    // when the fleet next starts, rather than the edit being lost on it.
    server: {
        list: async () => {
            const response = await client.get('/api/fleet/settings')
            return response.data;
        },
        update: async data => {
            const response = await client.put('/api/fleet/settings', data)
            return response.data;
        },
        // The values the game ships in server-settings.example.json, used to mark
        // a field that still holds its default.
        defaults: async () => {
            const response = await client.get('/api/fleet/settings/defaults')
            return response.data;
        }
    },
    game: {
        list: async () => {
            const response = await client.get('/api/fleet/config');
            return response.data;
        },
        modSettings: async () => {
            const response = await client.get('/api/fleet/game-settings');
            return response.data;
        },
        saveModSettings: async changes => {
            const response = await client.post('/api/fleet/game-settings', {changes});
            return response.data;
        }
    },
    // The fleet's reference. It belongs to the mod set, which is the manager's, and the run
    // that takes it is the manager's own game -- so this is not node-scoped and works with
    // no server at all.
    reference: {
        status: async () => {
            const response = await client.get('/api/fleet/settings/reference');
            return response.data;
        },
        generate: async () => {
            const response = await client.post('/api/fleet/settings/reference');
            return response.data;
        }
    }
}