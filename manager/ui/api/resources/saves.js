import client from "../client";
import uploadFiles from "../upload";

// A save is one archive: every server's save and the facts that make them a fleet.
//
// Converting is the upload path: one world goes in and comes back as the fleet's version of
// it, cut down to one surface per server.
export default {
    list: async () => {
        const response = await client.get('/api/fleet/saves');
        return response.data;
    },
    take: async name => {
        const response = await client.post('/api/fleet/saves/take', {name});
        return response.data;
    },
    load: async name => {
        const response = await client.post(`/api/fleet/saves/${encodeURIComponent(name)}/load`);
        return response.data;
    },
    // What each server opens on the next load, and the saves each one holds: the archive's own
    // copy is the default, but a server's save can be ahead of it.
    loadTargets: async () => {
        const response = await client.get('/api/fleet/load');
        return response.data;
    },
    setLoadTarget: async ({id, choice}) => {
        const response = await client.post('/api/fleet/load', {id, choice});
        return response.data;
    },
    remove: async name => {
        const response = await client.delete(`/api/fleet/saves/${encodeURIComponent(name)}`);
        return response.data;
    },
    upload: async (files, onProgress) => uploadFiles(files, {
        url: '/api/fleet/saves/convert',
        field: 'savefile',
        onProgress
    }),
    clean: async name => (await client.post(`/api/fleet/saves/${encodeURIComponent(name)}/clean`)).data,
    measure: async name => (await client.post(`/api/fleet/saves/${encodeURIComponent(name)}/measure`)).data,
    detail: async name => {
        const response = await client.get(`/api/fleet/saves/${encodeURIComponent(name)}`);
        return response.data;
    },
    cancelConvert: async () => (await client.post('/api/fleet/saves/convert/cancel')).data,
    convertStatus: async () => (await client.get('/api/fleet/saves/convert/status')).data,
    downloadURL: name => `/api/fleet/saves/${encodeURIComponent(name)}/download`
}
