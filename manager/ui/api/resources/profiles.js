import client from "../client";

const profiles = {
    list: async () => (await client.get("/api/profiles")).data,
    active: async () => (await client.get("/api/profiles/active")).data,
    create: async (name, type) => (await client.post("/api/profiles", {name, type})).data,
    createWorld: async (name, type) => (await client.post("/api/profiles/world", {name, type}, {timeout: 0})).data,
    convert: async name => (await client.post(`/api/profiles/${encodeURIComponent(name)}/convert`, {}, {timeout: 0})).data,
    activate: async name => (await client.post(`/api/profiles/${encodeURIComponent(name)}/activate`)).data,
    rename: async (name, next) => (await client.post(`/api/profiles/${encodeURIComponent(name)}/rename`, {name: next})).data,
    deleteChallenge: async name => (await client.post(`/api/profiles/${encodeURIComponent(name)}/delete-challenge`)).data,
    remove: async (name, code) => (await client.delete(`/api/profiles/${encodeURIComponent(name)}`, {data: {code}})).data,
    status: async name => (await client.get(`/api/profiles/${encodeURIComponent(name)}/status`)).data,
    import: async (name, file, type, onProgress) => {
        const form = new FormData();
        form.append("name", name);
        form.append("type", type);
        form.append("savefile", file);

        const response = await client.post("/api/profiles/import", form, {
            headers: {
                // The client defaults to application/json. A FormData body must override
                // that, or the manager receives no multipart boundary and rejects it.
                "Content-Type": "multipart/form-data",
            },
            onUploadProgress: event => {
                if (onProgress && event.total) {
                    onProgress(Math.round((event.loaded / event.total) * 100));
                }
            },
            timeout: 0,
        });
        return response.data;
    },
};

export default profiles;
