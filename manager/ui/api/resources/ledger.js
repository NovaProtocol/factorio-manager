import client from "../client";

const ledger = {
    overview: async profile => (await client.get(`/api/profiles/${encodeURIComponent(profile)}/ledger`)).data,
    cargo: async (profile, planet) => (await client.get(
        `/api/profiles/${encodeURIComponent(profile)}/ledger/cargo?planet=${encodeURIComponent(planet)}`
    )).data,
};

export default ledger;
