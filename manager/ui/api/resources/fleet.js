import client from "../client";

// The fleet, as one thing. Nothing here names a server.
export default {
    start: async () => (await client.post("/api/fleet/start")).data,
    stop: async () => (await client.post("/api/fleet/stop")).data,
    kill: async () => (await client.post("/api/fleet/kill")).data,
    pause: async paused => (await client.post("/api/fleet/pause", {paused})).data,
    logs: async () => (await client.get("/api/fleet/logs")).data,

    saveStatus: async () => (await client.get("/api/fleet/save")).data,
    saveNow: async () => (await client.post("/api/fleet/save")).data,
    saveAndStop: async () => (await client.post("/api/fleet/save-and-stop", {})).data,
    setSaveSchedule: async (interval_minutes, retention) =>
        (await client.put("/api/fleet/save/schedule", {interval_minutes, retention})).data,

    setSpeeds: async speeds => (await client.post("/api/fleet/speed", {speeds})).data,
    version: async () => (await client.get("/api/fleet/version")).data,
    checkVersion: async version => (await client.get("/api/fleet/version/check", {params: {version}})).data,
    setVersion: async version => (await client.post("/api/fleet/version", {version})).data,
};
