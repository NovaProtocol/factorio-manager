import client from "../client";

const control = {
    status: async () => (await client.get("/api/control")).data,
    start: async profile => (await client.post("/api/control/start", {profile})).data,
    save: async () => (await client.post("/api/control/save")).data,
    saveAndStop: async () => (await client.post("/api/control/save-and-stop")).data,
    stop: async () => (await client.post("/api/control/stop")).data,
    kill: async () => (await client.post("/api/control/kill")).data,
    profileStatus: async name => (await client.get(`/api/profiles/${encodeURIComponent(name)}/status`)).data,
};

export default control;
