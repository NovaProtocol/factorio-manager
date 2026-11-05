import client from "../client";

const profiles = {
    list: async () => (await client.get("/api/profiles")).data,
    active: async () => (await client.get("/api/profiles/active")).data,
    create: async name => (await client.post("/api/profiles", {name})).data,
    activate: async name => (await client.post(`/api/profiles/${encodeURIComponent(name)}/activate`)).data,
    remove: async name => (await client.delete(`/api/profiles/${encodeURIComponent(name)}`)).data,
    import: async (name, file, onProgress) => {
        const form = new FormData();
        form.append("name", name);
        form.append("savefile", file);

        const response = await client.post("/api/profiles/import", form, {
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
