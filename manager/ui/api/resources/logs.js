import client from "../client";

export default {
    all: async () => (await client.get("/api/fleet/logs")).data,
};
