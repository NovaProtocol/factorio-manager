import React, {useEffect, useState} from "react";
import Panel from "../components/Panel";
import Button from "../components/Button";
import ConfirmDialog from "../components/ConfirmDialog";
import {Dropdown} from "../components/SettingsControls";
import fleet from "../../api/resources/fleet";
import saves from "../../api/resources/saves";

// The world's controls.
//
// One world, so every control is about all of it: the save that is taken, the servers that stop and
// the world that is started are the whole fleet's, never one server's.
const Controls = ({board, isAdmin}) => {
    const [busy, setBusy] = useState("");
    const [confirm, setConfirm] = useState(null);
    const [result, setResult] = useState(null);

    // Which world Start opens: "Latest" is each server's own newest save, and an archive is the
    // whole world as it was when it was taken.
    const [target, setTarget] = useState("latest");
    const [archives, setArchives] = useState([]);

    // When the world was last saved, and the clock the interface counts from it. It is the manager's
    // clock and not the browser's: nothing at all while the world is down, and from the start of
    // this session otherwise, so a world opened today reads 0 rather than the night since its last
    // save.
    const [saveState, setSaveState] = useState(null);
    const [readAt, setReadAt] = useState(Date.now());
    const [now, setNow] = useState(Date.now());

    const running = (board || []).filter(server => server.running).length;

    useEffect(() => {
        saves.list().then(list => setArchives(list || [])).catch(() => setArchives([]));
    }, []);

    useEffect(() => {
        const poll = () => fleet.saveStatus()
            .then(state => {
                setSaveState(state);
                setReadAt(Date.now());
            })
            .catch(() => setSaveState(null));
        poll();
        const timer = setInterval(poll, 10000);
        return () => clearInterval(timer);
    }, []);

    useEffect(() => {
        const timer = setInterval(() => setNow(Date.now()), 1000);
        return () => clearInterval(timer);
    }, []);

    const sinceLastSave = () => {
        // Nothing to count while the world is down: the manager answers zero for it, and this
        // must not add the seconds since the page was opened on top of that.
        if (running === 0) {
            return "00:00:00";
        }

        // Otherwise the manager's own number, plus however long ago it was read.
        const base = (saveState && saveState.seconds_since_save) || 0;
        const seconds = Math.max(0, Math.floor(base + (now - readAt) / 1000));

        const pad = value => String(value).padStart(2, "0");
        return `${pad(Math.floor(seconds / 3600))}:${pad(Math.floor(seconds / 60) % 60)}:${pad(seconds % 60)}`;
    };

    const act = async (label, action) => {
        setBusy(label);
        setResult(null);
        try {
            const answer = await action();
            setResult({label, answer});
        } catch (error) {
            setResult({label, error: error && error.response ? String(error.response.data) : "it did not finish"});
        } finally {
            setBusy("");
            fleet.saveStatus().then(setSaveState).catch(() => setSaveState(null));
        }
    };

    // Start opens the chosen world. An archive goes back on all six before they start: half a world
    // loaded is not the world that was saved.
    const startWorld = () =>
        target === "latest" ? act("start", () => fleet.start()) : act(`load ${target}`, () => saves.load(target));

    const answers = () => {
        if (!result) {
            return null;
        }
        if (result.error) {
            return <p className="mt-3 text-red font-bold">{result.error}</p>;
        }

        // A save answers with what each server did on the way out, a start with what each server
        // said. Both are a map of server to answer.
        const answer = result.answer || {};
        const servers = answer.stopped || answer.restored;
        if (!servers) {
            return null;
        }

        return (
            <div className="mt-3 text-sm">
                <div className="text-gray-light">{result.label}:</div>
                {Object.entries(servers).map(([server, said]) => (
                    <div key={server} className={said === "ok" ? "" : "text-red-light"}>
                        <span className="text-gray-light">{server}: </span>{said}
                    </div>
                ))}
            </div>
        );
    };

    return (
        <>
            <ConfirmDialog
                title="Force stop the world?"
                confirmLabel="Force stop"
                isOpen={confirm === "stop"}
                close={() => setConfirm(null)}
                onSuccess={() => act("force stop", () => fleet.kill())}
                content={<p>
                    Every server is killed on the spot and nothing is saved: everything since the last
                    save is lost. The fastest way down and the least careful.
                </p>}
            />

            <Panel
                className="mb-6"
                title="Server Control"
                content={
                    !isAdmin
                        ? <p className="text-gray-light">Only an admin controls the world.</p>
                        : <>
                            <div className="mb-4">
                                <div className="font-bold mb-1">Target save</div>
                                <div className="w-full md:w-1/2">
                                    <Dropdown value={target} onChange={setTarget}
                                              options={[{value: "latest", label: "Latest"}].concat(
                                                  archives.map(archive => ({value: archive.name, label: archive.name}))
                                              )}/>
                                </div>
                            </div>

                            <div className="flex flex-wrap gap-3">
                                {running > 0
                                    ? <>
                                        <Button isLoading={busy === "save and stop"}
                                                onClick={() => act("save and stop", () => fleet.saveAndStop(""))}>
                                            Save and Stop
                                        </Button>
                                        <Button isLoading={busy === "manual save"}
                                                onClick={() => act("manual save", () => fleet.saveNow())}>
                                            Manual Save
                                        </Button>
                                        <Button type="danger"
                                                isLoading={busy === "force stop"}
                                                onClick={() => setConfirm("stop")}>
                                            Force Stop
                                        </Button>
                                    </>
                                    : <Button type="success"
                                              isLoading={busy === "start" || busy.startsWith("load ")}
                                              onClick={startWorld}>
                                        Start
                                    </Button>}
                            </div>

                            <p className="mt-4">
                                Time since last saved: <span className="text-dirty-white">{sinceLastSave()}</span>
                                {saveState && saveState.running &&
                                    <span className="text-orange ml-2">saving now ...</span>}
                            </p>

                            {answers()}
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
        </>
    );
};

export default Controls;
