import client from "../client";

export default {
    all: async () => (await client.get("/api/fleet/logs")).data,
    // The ledger's own log reads no node, so it is fetched on its own: it has to open with the
    // fleet down, and while a profile other than the one that produced the lines is active.
    ledger: async () => (await client.get("/api/fleet/ledger/log?count=500")).data,
};
