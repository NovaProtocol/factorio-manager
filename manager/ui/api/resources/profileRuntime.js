import client from "../client";

const base = name => `/api/profiles/${encodeURIComponent(name)}/runtime`;

export default {
    research: async name => (await client.get(`${base(name)}/research`)).data,
    planets: async name => (await client.get(`${base(name)}/planets`)).data,
    platforms: async name => (await client.get(`${base(name)}/platforms`)).data,
    platform: async (name, index) => (await client.get(`${base(name)}/platforms/${index}`)).data,
    players: async name => (await client.get(`${base(name)}/players`)).data,
    iconURL: item => `/api/fleet/platforms/icon?item=${encodeURIComponent(item)}`,
};
