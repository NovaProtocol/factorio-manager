import client from "../client";

export default {
    hub: async planet => (await client.get("/api/fleet/platforms/hub", {params: {planet}})).data,
    detail: async () => (await client.get("/api/fleet/platforms/detail")).data,
    syncStatus: async () => (await client.get("/api/fleet/platforms/sync-status")).data,
};
