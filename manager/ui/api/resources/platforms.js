import client from "../client";

export default {
    list: async () => (await client.get("/api/fleet/platforms")).data,
    hub: async planet => (await client.get("/api/fleet/platforms/hub", {params: {planet}})).data,
    detail: async () => (await client.get("/api/fleet/platforms/detail")).data,
    resync: async () => (await client.post("/api/fleet/platforms/resync")).data,
    syncStatus: async () => (await client.get("/api/fleet/platforms/sync-status")).data,
};
