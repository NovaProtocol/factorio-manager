import React, {useEffect, useState} from "react";
import Panel from "../../../components/Panel";
import Button from "../../../components/Button";
import client from "../../../../api/client";

// Where each server tells players to look for it.
//
// The address a node carries is the one the *manager* reaches it on, which is not always the
// one a player's game should be handed -- the same fleet answers on a LAN address and on a
// tailnet one, and a game can only be given one of them. This is that choice, per server.
const Addresses = () => {
    const [addresses, setAddresses] = useState({});
    const [draft, setDraft] = useState({});
    const [saving, setSaving] = useState(null);
    const [saved, setSaved] = useState(null);

    const load = () => client.get('/api/fleet/address').then(response => {
        setAddresses(response.data);
        setDraft(response.data);
    });

    useEffect(() => {
        load();
    }, []);

    const save = id => {
        setSaving(id);
        client.post('/api/fleet/address', {id, address: draft[id] || ''})
            .then(load)
            .then(() => setSaved(id))
            .finally(() => setSaving(null));
    };

    return (
        <Panel
            className="mb-6"
            title="Player-facing address"
            content={
                <>
                    <p className="mb-4 text-gray-light">
                        The address the fleet hands a game when it sends a player to another
                        server. It has to be reachable by the player's own machine, which is
                        not always the address the manager talks to the server on. Empty it
                        to go back to the server's configured address.
                    </p>
                    {Object.keys(addresses).sort().map(id => (
                        <div key={id} className="flex items-center mb-2">
                            <span className="w-32 shrink-0">{id}</span>
                            <input className="shadow appearance-none border py-1 px-2 text-black mr-2"
                                   value={draft[id] === undefined ? "" : draft[id]}
                                   onChange={event => setDraft({...draft, [id]: event.target.value})}/>
                            <Button size="sm" isLoading={saving === id} onClick={() => save(id)}>Save</Button>
                            {saved === id && <span className="ml-2 text-xs text-green">saved</span>}
                        </div>
                    ))}
                </>
            }
        />
    );
};

export default Addresses;
