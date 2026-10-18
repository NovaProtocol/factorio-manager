import React, {useEffect, useState} from "react";
import Panel from "../components/Panel";
import Button from "../components/Button";
import ConfirmDialog from "../components/ConfirmDialog";
import {Dropdown} from "../components/SettingsControls";
import fleet from "../../api/resources/fleet";
import saves from "../../api/resources/saves";

// The world's controls.
//
// The fleet is one world, so a control is about all of it: saving and stopping the world is
// six servers stopping together, and killing it is six servers dropping what they have.
const Controls = ({board, isAdmin}) => {
    const [busy, setBusy] = useState("");
    const [confirm, setConfirm] = useState(null);
    const [result, setResult] = useState(null);

    // The saved worlds, and which one a load would open. "latest" is the default because it is
    // what starting a stopped fleet has always meant: every server opens its own newest save.
    const [archives, setArchives] = useState([]);
    const [choice, setChoice] = useState("latest");
    const [loadingWorld, setLoadingWorld] = useState(false);
    const [loadError, setLoadError] = useState(null);

    const running = (board || []).filter(server => server.running).length;
    const total = (board || []).length;
    const paused = (board || []).some(server => server.paused);

    // An archive is the only place a whole fleet's saves exist together, so the list is the
    // manager's own: one entry per take, named by when it was taken.
    useEffect(() => {
        saves.list().then(list => setArchives(list || [])).catch(() => setArchives([]));
    }, []);

    const act = async (label, action) => {
        setBusy(label);
        try {
            setResult({label, servers: await action()});
        } finally {
            setBusy("");
        }
    };

    // Loading a saved world is one action for all six: the archive was written with every
    // server's save in it at the same moment, so it goes back the same way. Pointing the fleet
    // at one server's file instead is how a world ends up with two of the same thing.
    const loadWorld = async () => {
        setLoadingWorld(true);
        setLoadError(null);
        setResult(null);

        try {
            if (choice === "latest") {
                setResult({label: "started on each server's newest save", servers: await fleet.start()});
            } else {
                const answer = await saves.load(choice);
                setResult({
                    label: `loaded ${choice}`,
                    servers: answer && answer.started,
                    opened: (answer && answer.opened) || {},
                });
            }
        } catch (error) {
            setLoadError(error && error.response ? String(error.response.data) : "the load did not finish");
        } finally {
            setLoadingWorld(false);
        }
    };

    const archiveOptions = () => {
        const options = [{value: "latest", label: "Load latest (each server's own newest save)"}];

        archives.forEach(archive => {
            const taken = archive.created_at ? ` - taken ${new Date(archive.created_at).toLocaleString()}` : "";
            options.push({value: archive.name, label: `${archive.name}${taken}`});
        });

        return options;
    };

    return (
        <>
            <Panel
                className="mb-6"
                title="Load a saved world"
                actions={
                    isAdmin &&
                        <Button size="sm" type="success"
                                isLoading={loadingWorld}
                                onClick={() => choice === "latest" ? loadWorld() : setConfirm("load")}>
                            {choice === "latest" ? "Start on the latest" : `Load ${choice}`}
                        </Button>
                }
                content={
                    <>
                        <p className="mb-4 text-gray-light">
                            One world at a time. An archive holds every server's save, all taken at
                            the same moment, so loading one puts the whole world back as it was —
                            six separate saves are how a fleet ends up with two of the same thing.
                        </p>

                        <div className="flex flex-wrap items-center gap-3">
                            <div className="w-full md:w-2/3">
                                <Dropdown value={choice} onChange={setChoice} options={archiveOptions()}/>
                            </div>
                        </div>

                        {archives.length === 0 &&
                            <p className="mt-3 text-gray-light">
                                No saved worlds yet. "Save the world now" on the Saves page puts all six
                                into one archive.
                            </p>
                        }

                        {loadError &&
                            <p className="mt-3 text-red font-bold">{loadError}</p>
                        }

                        {result && !loadError &&
                            <div className="mt-4 text-sm">
                                <div className="text-gray-light">{result.label}:</div>
                                {Object.entries(result.servers || {}).map(([server, answer]) => {
                                    const opened = result.opened && result.opened[server];
                                    return (
                                        <div key={server} className={answer === "ok" ? "" : "text-red-light"}>
                                            <span className="text-gray-light">{server}: </span>
                                            {answer === "ok" ? (opened || "started") : answer}
                                        </div>
                                    );
                                })}
                            </div>}
                    </>
                }
            />

            <ConfirmDialog
                title={`Load ${confirm === "load" ? choice : ""}?`}
                confirmLabel="Load it"
                isOpen={Boolean(confirm)}
                close={() => setConfirm(null)}
                onSuccess={loadWorld}
                content={
                    <>
                        <p className="mb-3">
                            Every server is stopped <span className="text-dirty-white">without saving</span>, because a
                            server saving on its way down would put the world being replaced straight back over the one
                            being loaded.
                        </p>
                        <p>
                            Then each server is handed the save this archive holds for it and started on it. The
                            whole world goes back together, not server by server.
                        </p>
                    </>
                }
            />

            <Panel
                className="mb-6"
                title="The world"
                content={
                    <>
                        <p className="mb-4">
                            {running} of {total} servers running{paused ? ", paused" : ""}.
                            Everything here acts on all of them.
                        </p>

                        {isAdmin &&
                            <div className="flex flex-wrap gap-3">
                                <Button isLoading={busy === "start"} onClick={() => act("start", () => fleet.start())}>
                                    Start
                                </Button>
                                <Button isLoading={busy === "stop"} onClick={() => act("stop", () => fleet.stop())}>
                                    Save and stop
                                </Button>
                                <Button isLoading={busy === "pause"}
                                        onClick={() => act("pause", () => fleet.pause(!paused))}>
                                    {paused ? "Resume" : "Pause"}
                                </Button>
                                <Button type="danger" onClick={() => setConfirm(true)}>
                                    Kill without saving
                                </Button>
                            </div>
                        }

                        {result &&
                            <div className="mt-4 text-sm">
                                <div className="text-gray-light">{result.label}:</div>
                                {Object.entries(result.servers || {}).map(([server, answer]) => (
                                    <div key={server}>
                                        <span className="text-gray-light">{server}: </span>{answer}
                                    </div>
                                ))}
                            </div>
                        }
                    </>
                }
            />

            <Panel
                title="The servers"
                content={
                    <table className="w-full">
                        <thead>
                        <tr className="text-left py-1 text-gray-light">
                            <th className="pr-4">Server</th>
                            <th className="pr-4">Running</th>
                            <th className="pr-4">Paused</th>
                            <th className="pr-4">Kind</th>
                            <th className="pr-4">Destinations</th>
                            <th className="pr-4">Mod</th>
                        </tr>
                        </thead>
                        <tbody>
                        {(board || []).map(server => (
                            <tr key={server.id}>
                                <td className="pr-4 py-1">{server.id}</td>
                                <td className="pr-4 py-1">{server.running ? "yes" : "no"}</td>
                                <td className="pr-4 py-1">{server.paused ? "yes" : "-"}</td>
                                <td className="pr-4 py-1">{server.kind || "-"}</td>
                                <td className="pr-4 py-1">{server.destinations ?? "-"}</td>
                                <td className="pr-4 py-1">
                                    {(server.installed_mods || []).map(mod => `${mod.name} ${mod.version}`).join(", ") || "-"}
                                </td>
                            </tr>
                        ))}
                        {(!board || board.length === 0) &&
                            <tr><td colSpan={6} className="text-gray-light">No server has answered yet.</td></tr>}
                        </tbody>
                    </table>
                }
            />

            <ConfirmDialog
                title="Kill the world without saving?"
                content={<p>
                    Every server stops immediately and nothing is saved, deliberately: five
                    servers saving while one is missing is a world that has moved on without a
                    part of itself, and losing the ticks since the last save is the lesser thing.
                </p>}
                isOpen={confirm === true}
                close={() => setConfirm(null)}
                confirmLabel="Kill it"
                onSuccess={() => act("kill", () => fleet.kill())}
            />
        </>
    );
};

export default Controls;
