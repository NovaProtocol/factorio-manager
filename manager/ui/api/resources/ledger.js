import client from "../client";

const ledger = {
    overview: async profile => (await client.get(`/api/profiles/${encodeURIComponent(profile)}/ledger`)).data,
};

export default ledger;
