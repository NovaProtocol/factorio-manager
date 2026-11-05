import client from "../client";

// A bundle is one archive: every server's save and the facts that make them a fleet. The
// profile's autosave directory is the history; the live saves are the current world.
export default {
    list: async () => (await client.get("/api/fleet/saves")).data,
    load: async name => (await client.post(`/api/fleet/saves/${encodeURIComponent(name)}/load`)).data,
    remove: async name => (await client.delete(`/api/fleet/saves/${encodeURIComponent(name)}`)).data,
    clean: async name => (await client.post(`/api/fleet/saves/${encodeURIComponent(name)}/clean`)).data,
    measure: async name => (await client.post(`/api/fleet/saves/${encodeURIComponent(name)}/measure`)).data,
    applySettings: async name => (await client.post(`/api/fleet/saves/${encodeURIComponent(name)}/settings`)).data,
    detail: async name => (await client.get(`/api/fleet/saves/${encodeURIComponent(name)}`)).data,
    downloadURL: name => `/api/fleet/saves/${encodeURIComponent(name)}/download`,
};
