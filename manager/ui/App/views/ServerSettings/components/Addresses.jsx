import React, {useEffect, useState} from "react";
import Panel from "../../../components/Panel";
import Button from "../../../components/Button";
import ConfirmDialog from "../../../components/ConfirmDialog";
import client from "../../../../api/client";
import CustomServers from "./CustomServers";
import {instanceName} from "./names";

// The fleet's instances, and where each one tells players to look for it.
//
// The address a node carries is the one the *manager* reaches it on, which is not always the
// one a player's game should be handed. That choice belongs here, per instance. The internal
// checkbox says whether this manager hosts the instance at all; an external one is assumed to
// exist and work.
const Addresses = ({single = false}) => {
    const [instances, setInstances] = useState([]);
    const [draft, setDraft] = useState({});
    const [saving, setSaving] = useState(null);
    const [saved, setSaved] = useState(null);
    const [confirm, setConfirm] = useState(null);
    const [error, setError] = useState(null);

    const load = () => client.get("/api/instances").then(response => {
        setInstances(response.data);
        const addresses = {};
        response.data.forEach(instance => {
            addresses[instance.id] = instance.address || "";
        });
        setDraft(addresses);
    });

    useEffect(() => {
        load();
    }, []);

    const update = (id, payload) => client.post(`/api/instances/${id}`, payload).then(load);

    const saveAddress = id => {
        setSaving(id);
        setError(null);
        update(id, {address: draft[id] || ""})
            .then(() => {
                setSaved(id);
                setTimeout(() => setSaved(null), 1500);
            })
            .catch(err => setError(err.response?.data?.error || "could not save the address"))
            .finally(() => setSaving(null));
    };

    const setInternal = (instance, internal) => {
        setError(null);
        return update(instance.id, {internal}).catch(err => {
            setError(err.response?.data?.error || "could not change hosting");
        });
    };

    const core = instances
        .filter(instance => instance.kind !== "custom")
        .filter(instance => !single || instance.id === "nauvis");
    const custom = single ? [] : instances.filter(instance => instance.kind === "custom");
    const planets = single ? [] : instances
        .filter(instance => instance.kind === "planet")
        .map(instance => instance.id);
    const nameOf = instance => single ? "World" : instanceName(instance);

    return (
        <>
            <Panel
                className="mb-6"
                title={single ? "Server Instance" : "Server Instances"}
                content={
                    <>
                        {error && <p className="mb-4 text-red">{error}</p>}
                        {core.map(instance => (
                            <div key={instance.id} className="flex flex-wrap items-center mb-2">
                                <span className="w-40 shrink-0">{nameOf(instance)}</span>
                                <input
                                    className="shadow appearance-none border py-1 px-2 text-black mr-2 w-64"
                                    value={draft[instance.id] === undefined ? "" : draft[instance.id]}
                                    onChange={event => setDraft({...draft, [instance.id]: event.target.value})}/>
                                <Button size="sm" isLoading={saving === instance.id}
                                        onClick={() => saveAddress(instance.id)}>Save</Button>
                                <label className="ml-4 flex items-center text-sm">
                                    <input
                                        className="mr-2 leading-tight"
                                        type="checkbox"
                                        checked={Boolean(instance.internal)}
                                        onChange={event => {
                                            if (event.target.checked) {
                                                setInternal(instance, true);
                                            } else {
                                                setConfirm(instance);
                                            }
                                        }}/>
                                    Internal
                                </label>
                                {saved === instance.id && <span className="ml-2 text-xs text-green">saved</span>}
                            </div>
                        ))}
                        {core.length === 0 && <p className="text-gray-light">No instances reported.</p>}
                    </>
                }
            />
            {!single && (
                <ConfirmDialog
                    title="Make this instance external?"
                    content={
                        <p>
                            The manager will stop supervising {confirm ? instanceName(confirm) : "this server"}
                            {" "}and assume an instance exists at its address. Its container is stopped, not
                            deleted, so this can be undone.
                        </p>
                    }
                    isOpen={confirm !== null}
                    close={() => setConfirm(null)}
                    onSuccess={() => setInternal(confirm, false)}
                    confirmLabel="Make external"
                />
            )}
            {!single && <CustomServers instances={custom} planets={planets} reload={load}/>}
        </>
    );
};

export default Addresses;
