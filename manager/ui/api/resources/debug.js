import client from "../client";

export default {
    checks: async () => (await client.get("/api/fleet/debug")).data,
    run: async (check, fix = false) => (await client.post(`/api/fleet/debug/${encodeURIComponent(check)}`, {fix})).data,
};
