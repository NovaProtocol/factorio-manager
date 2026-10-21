import React, {useState} from "react";
import Panel from "../../../components/Panel";
import Button from "../../../components/Button";
import Modal from "../../../components/Modal";
import ConfirmDialog from "../../../components/ConfirmDialog";
import client from "../../../../api/client";
import SurfaceEditor from "./SurfaceEditor";
import {instanceName} from "./names";

// Custom servers are instances whose name matters: it is the label of their button on the
// in-game map. A planet's name does not matter, because it is the planet's; this name is the
// button a player reads.
const blankForm = {
    name: "",
    internal: true,
    address: "",
    research: "none",
    editor: false,
};

const CustomServers = ({instances, planets, reload}) => {
    const [editing, setEditing] = useState(null);
    const [form, setForm] = useState(blankForm);
    const [surfaces, setSurfaces] = useState([]);
    const [error, setError] = useState(null);
    const [saving, setSaving] = useState(false);
    const [deleting, setDeleting] = useState(null);
    const [surfaceEditing, setSurfaceEditing] = useState(null);
    const [surfaceDeleting, setSurfaceDeleting] = useState(null);
    // The surfaces editor is its own modal, opened from the row. It is the obvious place to
    // change a surface, rather than a section buried at the bottom of the server form.
    const [surfaceOwner, setSurfaceOwner] = useState(null);
    const [surfaceError, setSurfaceError] = useState(null);
    const [savingSurfaces, setSavingSurfaces] = useState(false);
    const [serverError, setServerError] = useState(null);

    const openNew = () => {
        setForm({...blankForm});
        setSurfaces([]);
        setError(null);
        setServerError(null);
        setEditing({new: true});
    };

    const openEdit = instance => {
        setForm({
            name: instance.name,
            internal: Boolean(instance.internal),
            address: instance.address || "",
            research: instance.research || "none",
            editor: Boolean(instance.editor),
        });
        // An external instance owns its own surfaces; the manager keeps none for it.
        setSurfaces(instance.internal ? (instance.surfaces || []).map(surface => ({...surface})) : []);
        setError(null);
        setServerError(null);
        setEditing(instance);
    };

    const close = () => {
        setEditing(null);
        setSurfaceEditing(null);
        setSurfaceDeleting(null);
    };

    const save = () => {
        setSaving(true);
        setError(null);

        // An external server is only a name and an address: sending research, editor or
        // surfaces would describe a game this manager does not have.
        const payload = form.internal
            ? {...form, surfaces}
            : {name: form.name, internal: false, address: form.address};
        const request = editing?.new
            ? client.post("/api/instances", payload)
            : client.post(`/api/instances/${editing.id}`, payload);

        request
            .then(reload)
            .then(close)
            .catch(err => setError(err.response?.data?.error || "could not save the server"))
            .finally(() => setSaving(false));
    };

    const remove = instance => client.delete(`/api/instances/${instance.id}`)
        .then(reload)
        .catch(err => setServerError(err.response?.data?.error || "could not delete the server"));

    const openSurfaces = instance => {
        setSurfaces((instance.surfaces || []).map(surface => ({...surface})));
        setSurfaceError(null);
        setServerError(null);
        setSurfaceOwner(instance);
    };

    const closeSurfaces = () => {
        setSurfaceOwner(null);
        setSurfaceEditing(null);
        setSurfaceDeleting(null);
    };

    const saveSurfaces = () => {
        setSavingSurfaces(true);
        setSurfaceError(null);
        client.post(`/api/instances/${surfaceOwner.id}`, {surfaces})
            .then(reload)
            .then(closeSurfaces)
            .catch(err => setSurfaceError(err.response?.data?.error || "could not save the surfaces"))
            .finally(() => setSavingSurfaces(false));
    };

    const saveSurface = surface => {
        if (surfaceEditing === "new") {
            setSurfaces([...surfaces, {...surface, primary: surfaces.length === 0}]);
        } else {
            const next = [...surfaces];
            next[surfaceEditing] = {...surface, primary: surfaces[surfaceEditing].primary};
            setSurfaces(next);
        }
        setSurfaceEditing(null);
    };

    const removeSurface = index => {
        setSurfaces(surfaces.filter((_, position) => position !== index));
        setSurfaceDeleting(null);
    };

    return (
        <>
            <Panel
                className="mb-6"
                title="Custom Servers"
                content={
                    <>
                        {serverError && <p className="mb-3 text-red">{serverError}</p>}
                        <div className="mb-4">
                            <Button size="sm" type="success" onClick={openNew}>Add custom server</Button>
                            <p className="mt-2 text-sm text-gray-light">
                                A custom server is a world of its own, with a button on the in-game map.
                                Open it here to set its name, hosting, research and surfaces.
                            </p>
                        </div>
                        {instances.map(instance => (
                            <div key={instance.id} className="flex flex-wrap items-center mb-2">
                                <span className="w-48 shrink-0">{instanceName(instance)}</span>
                                <span className="w-28 text-xs text-gray-light">
                                    {instance.internal ? "internal" : "external (relay)"}
                                </span>
                                <span className="w-56 text-gray-light">{instance.address}</span>
                                <span className="w-28 mr-2 text-xs text-gray-light">
                                    {instance.internal ? `${instance.research || "none"} research` : "its own research"}
                                </span>
                                {instance.internal &&
                                    <Button size="sm" className="mr-2"
                                            onClick={() => openSurfaces(instance)}>Surfaces</Button>}
                                <Button size="sm" className="mr-2"
                                        onClick={() => openEdit(instance)}>Edit server</Button>
                                <Button size="sm" type="danger"
                                        onClick={() => setDeleting(instance)}>Delete</Button>
                            </div>
                        ))}
                        {instances.length === 0 && (
                            <p className="mb-4 text-gray-light">
                                No custom servers yet. "Add custom server" opens the editor.
                            </p>
                        )}
                    </>
                }
            />

            <Modal
                title={editing?.new ? "Add custom server" : "Edit custom server"}
                isOpen={editing !== null}
                content={
                    <>
                        {error && <p className="mb-3 text-red">{error}</p>}

                        <label className="block mb-1 text-sm">Name (the map button's label)</label>
                        <input
                            className="shadow appearance-none border w-full py-1 px-2 mb-3 text-black"
                            value={form.name}
                            onChange={event => setForm({...form, name: event.target.value})}/>

                        <label className="flex items-center mb-3 text-sm">
                            <input
                                type="checkbox"
                                className="mr-2"
                                checked={form.internal}
                                onChange={event => setForm({...form, internal: event.target.checked})}/>
                            Internal (this manager hosts it)
                        </label>

                        <label className="block mb-1 text-sm">Player-facing address (ip:port)</label>
                        <input
                            className="shadow appearance-none border w-full py-1 px-2 mb-3 text-black"
                            value={form.address}
                            disabled={form.internal}
                            onChange={event => setForm({...form, address: event.target.value})}/>

                        <label className="block mb-1 text-sm">Research</label>
                        <select
                            className="shadow appearance-none border w-full py-1 px-2 mb-3 text-black disabled:opacity-50"
                            value={form.research}
                            disabled={!form.internal}
                            onChange={event => setForm({...form, research: event.target.value})}>
                            <option value="none">None: independent, never feeds the fleet</option>
                            <option value="copy">Copy the fleet once, then independent</option>
                            <option value="all">Unlock everything</option>
                        </select>
                        {!form.internal &&
                            <p className="mb-3 text-xs text-gray-light">
                                External: the other server has its own research. The manager never reads
                                or writes it.
                            </p>}

                        <label className={`flex items-center mb-3 text-sm ${!form.internal ? "text-gray-light" : ""}`}>
                            <input
                                type="checkbox"
                                className="mr-2"
                                checked={form.editor}
                                disabled={!form.internal}
                                onChange={event => setForm({...form, editor: event.target.checked})}/>
                            Editor mode for players on this instance
                        </label>

                        <div className="mt-4 border-t border-gray-light pt-3">
                            <p className="mb-2 font-bold">Surfaces</p>
                            {!form.internal &&
                                <p className="mb-2 text-xs text-gray-light">
                                    External: its surfaces are the other server's. The manager only
                                    publishes this server's name and address as a button on the in-game map.
                                </p>}
                            {surfaces.map((surface, index) => (
                                <div key={surface.id || index} className="flex items-center mb-2">
                                    <span className="w-44 shrink-0">{surface.id}</span>
                                    <span className="w-24 text-xs text-gray-light">
                                        {surface.primary ? "primary" : "custom"}
                                    </span>
                                    <Button size="sm" className="mr-2"
                                            isDisabled={!form.internal}
                                            onClick={() => setSurfaceEditing(index)}>Edit</Button>
                                    <Button size="sm" type="danger"
                                            isDisabled={!form.internal || surface.primary}
                                            onClick={() => setSurfaceDeleting(index)}>Delete</Button>
                                </div>
                            ))}
                            <Button size="sm" isDisabled={!form.internal}
                                    onClick={() => setSurfaceEditing("new")}>Add surface</Button>
                        </div>
                    </>
                }
                actions={
                    <>
                        <Button size="sm" className="mr-2" onClick={close}>Cancel</Button>
                        <Button size="sm" type="success" isLoading={saving} onClick={save}>Save</Button>
                    </>
                }
            />

            <Modal
                title={surfaceOwner ? `Surfaces — ${instanceName(surfaceOwner)}` : "Surfaces"}
                isOpen={surfaceOwner !== null}
                content={
                    <>
                        {surfaceError && <p className="mb-3 text-red">{surfaceError}</p>}
                        {surfaces.map((surface, index) => (
                            <div key={surface.id || index} className="flex items-center mb-2">
                                <span className="w-48 shrink-0">{surface.id}</span>
                                <span className="w-24 text-xs text-gray-light">
                                    {surface.primary ? "primary" : "custom"}
                                </span>
                                <Button size="sm" className="mr-2"
                                        onClick={() => setSurfaceEditing(index)}>Edit</Button>
                                <Button size="sm" type="danger"
                                        isDisabled={surface.primary}
                                        onClick={() => setSurfaceDeleting(index)}>Delete</Button>
                            </div>
                        ))}
                        {surfaces.length === 0 && (
                            <p className="mb-3 text-gray-light">No surfaces yet.</p>
                        )}
                        <Button size="sm" onClick={() => setSurfaceEditing("new")}>Add surface</Button>
                    </>
                }
                actions={
                    <>
                        <Button size="sm" className="mr-2" onClick={closeSurfaces}>Cancel</Button>
                        <Button size="sm" type="success" isLoading={savingSurfaces}
                                isDisabled={surfaces.length === 0}
                                onClick={saveSurfaces}>Save surfaces</Button>
                    </>
                }
            />

            <SurfaceEditor
                isOpen={surfaceEditing !== null}
                surface={surfaceEditing === "new" ? null : surfaces[surfaceEditing]}
                planets={planets}
                close={() => setSurfaceEditing(null)}
                onSave={saveSurface}
            />

            <ConfirmDialog
                title="Delete this server?"
                content={
                    <p>
                        Remove {deleting ? instanceName(deleting) : "this server"} from the fleet?
                        {deleting && !deleting.internal
                            ? " Nothing on the external machine is touched."
                            : " Its instance and surfaces are deleted with it."}
                    </p>
                }
                isOpen={deleting !== null}
                close={() => setDeleting(null)}
                onSuccess={() => remove(deleting)}
                confirmLabel="Delete"
            />

            <ConfirmDialog
                title="Delete this surface?"
                content={
                    <p>
                        Delete {surfaceDeleting === null ? "this surface" : surfaces[surfaceDeleting]?.id}?
                        This cannot be undone.
                    </p>
                }
                isOpen={surfaceDeleting !== null}
                close={() => setSurfaceDeleting(null)}
                onSuccess={() => Promise.resolve(removeSurface(surfaceDeleting))}
                confirmLabel="Delete"
            />
        </>
    );
};

export default CustomServers;
