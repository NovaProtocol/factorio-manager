import React, {useCallback, useEffect, useState} from "react";
import Panel from "../../components/Panel";
import Button from "../../components/Button";
import ConfirmDialog from "../../components/ConfirmDialog";
import DataTable from "../../components/DataTable";
import Field from "../../components/Field";
import {Loading} from "../../components/Feedback";
import fleetResource from "../../../api/resources/fleet";
import savesResource from "../../../api/resources/saves";
import {useFleet} from "../../context/FleetContext";

const kindOf = name => {
    if (name.startsWith("auto-")) return "auto";
    if (name.startsWith("manual-")) return "manual";
    if (name.startsWith("import-")) return "import";
    return "bundle";
};

const size = bytes => bytes > (1 << 20)
    ? `${(bytes / (1 << 20)).toFixed(1)} MB`
    : `${Math.round((bytes || 0) / 1024)} KB`;

const Autosaves = () => {
    const fleet = useFleet();
    const [saves, setSaves] = useState([]);
    const [saveState, setSaveState] = useState(null);
    const [minutes, setMinutes] = useState("0");
    const [retention, setRetention] = useState("10");
    const [selected, setSelected] = useState(null);
    const [detail, setDetail] = useState(null);
    const [busy, setBusy] = useState("");
    const [loading, setLoading] = useState(true);
    const [error, setError] = useState(null);
    const [confirmLoad, setConfirmLoad] = useState(null);
    const [confirmDelete, setConfirmDelete] = useState(null);

    const load = useCallback(async () => {
        try {
            const [list, state] = await Promise.all([
                savesResource.list(),
                fleetResource.saveStatus(),
            ]);
            setSaves(Array.isArray(list) ? list : []);
            setSaveState(state);
            setMinutes(String(state?.interval_minutes ?? 0));
            setRetention(String(state?.retention ?? 10));
            setError(null);
        } catch (err) {
            setError(err?.response?.data || "Could not read the autosaves.");
        } finally {
            setLoading(false);
        }
    }, []);

    useEffect(() => {
        load();
    }, [load]);

    useEffect(() => {
        if (!selected) {
            setDetail(null);
            return;
        }
        let live = true;
        savesResource.detail(selected)
            .then(value => live && setDetail(value))
            .catch(() => live && setDetail(null));
        return () => { live = false; };
    }, [selected]);

    const saveSchedule = async () => {
        setBusy("schedule");
        try {
            await fleetResource.setSaveSchedule(parseInt(minutes, 10) || 0, parseInt(retention, 10) || 10);
            await load();
            window.flash("Autosave schedule saved.", "green");
        } catch (err) {
            setError(err?.response?.data || "Could not save the schedule.");
        } finally {
            setBusy("");
        }
    };

    const act = async (label, action) => {
        setBusy(label);
        setError(null);
        try {
            const answer = await action();
            await load();
            return answer;
        } catch (err) {
            setError(err?.response?.data || "It did not finish.");
        } finally {
            setBusy("");
        }
    };

    const doLoad = async name => {
        setConfirmLoad(null);
        await act("load", async () => {
            const answer = await savesResource.load(name);
            await fleet.refresh();
            window.flash(`Loaded ${name}.`, "green");
            return answer;
        });
    };

    const columns = [
        {key: "name", label: "Bundle"},
        {key: "kind", label: "Kind", render: save => kindOf(save.name)},
        {
            key: "created_at", label: "Taken",
            render: save => save.created_at ? new Date(save.created_at).toLocaleString() : "n/a",
        },
        {key: "size", label: "Size", align: "right", render: save => size(save.size)},
        {
            key: "actions", label: "", align: "right",
            render: save => (
                <div className="flex justify-end gap-3">
                    <button className="text-gray-light hover:text-orange" onClick={() => setSelected(save.name)}>Details</button>
                    <a className="text-gray-light hover:text-orange" href={savesResource.downloadURL(save.name)}>Download</a>
                    <button className="text-orange hover:text-dirty-white" onClick={() => setConfirmLoad(save.name)}>Load</button>
                    <button className="text-red hover:text-red-light" onClick={() => setConfirmDelete(save.name)}>Delete</button>
                </div>
            ),
        },
    ];

    return (
        <>
            <Panel
                title="Autosave"
                description="The manager saves the whole fleet on its own timer. The game's autosave is off."
                content={
                    <div className="flex flex-wrap items-end gap-4">
                        <Field label="Every (minutes, 0 is off)">
                            <input className="form-control w-28" type="number" min="0" value={minutes}
                                   onChange={event => setMinutes(event.target.value)}/>
                        </Field>
                        <Field label="Keep scheduled bundles">
                            <input className="form-control w-28" type="number" min="1" value={retention}
                                   onChange={event => setRetention(event.target.value)}/>
                        </Field>
                        <Button size="sm" isLoading={busy === "schedule"} onClick={saveSchedule}>Save</Button>
                        {saveState?.last_saved_at && (
                            <p className="hint pb-2">
                                Last saved {new Date(saveState.last_saved_at).toLocaleString()}
                                {saveState.last_archive ? ` · ${saveState.last_archive}` : ""}
                            </p>
                        )}
                    </div>
                }
            />

            <Panel
                title="World history"
                description="Each bundle is every server's live save at one moment, plus the fleet facts."
                flush={true}
                content={loading
                    ? <div className="p-6"><Loading/></div>
                    : <DataTable columns={columns} rows={saves} rowKey={save => save.name}
                                 empty="No bundles yet. A manual or scheduled save creates one."/>}
            />

            {error && <p className="text-red-light">{error}</p>}

            {selected && (
                <Panel title={`${selected}: what it holds`} content={
                    !detail ? <Loading label={`Reading ${selected}…`}/> : (
                        <>
                            <p className="mb-3 text-sm text-gray-light">
                                {size(detail.size)} · {detail.entries?.length || 0} servers
                                {detail.facts?.created_at ? ` · taken ${new Date(detail.facts.created_at).toLocaleString()}` : ""}
                            </p>
                            {detail.conflicts?.length > 0 && (
                                <div className="mb-3 border border-orange p-3">
                                    <p className="text-orange font-bold">This save has settings the current profile does not have.</p>
                                    <p className="hint mt-1">Use its settings before loading if you want custom worlds or surfaces restored.</p>
                                    <Button size="sm" type="success" className="mt-2"
                                            isLoading={busy === "settings"}
                                            onClick={() => act("settings", () => savesResource.applySettings(selected))}>
                                        Use this save's settings
                                    </Button>
                                </div>
                            )}
                            <DataTable
                                columns={[
                                    {key: "server", label: "Server"},
                                    {key: "kind", label: "Kind", render: entry => entry.kind || "n/a"},
                                    {key: "size", label: "Size", align: "right", render: entry => size(entry.size)},
                                    {key: "state", label: "State", render: entry => entry.state || "n/a"},
                                ]}
                                rows={detail.entries || []}
                                rowKey={entry => entry.server}
                                empty="The archive is empty."
                            />
                            <div className="mt-3 flex gap-3">
                                <Button size="sm" isLoading={busy === "measure"}
                                        onClick={() => act("measure", () => savesResource.measure(selected))}>
                                    Re-measure
                                </Button>
                                <Button size="sm" isLoading={busy === "clean"}
                                        onClick={() => act("clean", () => savesResource.clean(selected))}>
                                    Clean
                                </Button>
                            </div>
                        </>
                    )
                }/>
            )}

            <ConfirmDialog
                title="Load this world?"
                content={<p>
                    Loading {confirmLoad} replaces the current live saves and starts the fleet.
                    Anything since the last save is lost.
                </p>}
                isOpen={confirmLoad !== null}
                close={() => setConfirmLoad(null)}
                onSuccess={() => doLoad(confirmLoad)}
                confirmLabel="Load"
            />

            <ConfirmDialog
                title="Delete this bundle?"
                content={<p>Delete {confirmDelete}? This cannot be undone.</p>}
                isOpen={confirmDelete !== null}
                close={() => setConfirmDelete(null)}
                onSuccess={() => act("delete", async () => {
                    await savesResource.remove(confirmDelete);
                    setConfirmDelete(null);
                })}
                confirmLabel="Delete"
            />
        </>
    );
};

export default Autosaves;
