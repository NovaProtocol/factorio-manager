import client from "../client";

// One tail per server, which is what the grid of panels reads.
export default {
    all: async () => {
        const response = await client.get('/api/fleet/logs');
        return response.data;
    },
}
