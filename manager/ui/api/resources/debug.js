import client from "../client";

export default {
    checks: async () => (await client.get("/api/fleet/debug")).data,
    run: async (check, action = "check") => (await client.post(`/api/fleet/debug/${encodeURIComponent(check)}`, {action})).data,
    ledgerStatus: async () => (await client.get("/api/fleet/ledger/status")).data,
    state: async profile => (await client.get(`/api/profiles/${encodeURIComponent(profile)}/debug`)).data,
    setMode: async (profile, enabled) => (await client.post(`/api/profiles/${encodeURIComponent(profile)}/debug/mode`, {enabled})).data,
    runAction: async (profile, action) => (await client.post(`/api/profiles/${encodeURIComponent(profile)}/debug/action`, {action})).data,
};
