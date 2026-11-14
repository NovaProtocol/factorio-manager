import client from "../client";

const ledger = {
    overview: async profile => (await client.get(`/api/profiles/${encodeURIComponent(profile)}/ledger`)).data,
    cargo: async (profile, planet, side) => (await client.get(
        `/api/profiles/${encodeURIComponent(profile)}/ledger/cargo?planet=${encodeURIComponent(planet)}&side=${encodeURIComponent(side)}`
    )).data,
};

export default ledger;
