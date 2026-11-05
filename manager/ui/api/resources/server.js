import client from "../client";

export default {
    // The base mod's version is what the mod portal compares against. Any running node
    // reports it; the fleet's own version is the fallback while everything is down.
    factorioVersion: async () => {
        const nodes = (await client.get('/api/nodes')).data || [];
        const first = nodes.find(node => node.base_mod_version) || nodes[0];
        return {base_mod_version: first?.base_mod_version || first?.version || ''};
    },
}