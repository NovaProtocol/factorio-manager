import React, {useEffect, useState} from "react";
import Panel from "../components/Panel";
import Button from "../components/Button";
import ConfirmDialog from "../components/ConfirmDialog";
import Modal from "../components/Modal";
import {Dropdown} from "../components/SettingsControls";
import fleet from "../../api/resources/fleet";
import nodes from "../../api/resources/nodes";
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

    // The speed being typed, per server. Only what somebody has actually edited lives here: a row
    // nobody has touched reads the board, so what the game reports stays the record and an edit is
    // a draft until it is sent.
    const [speedEdits, setSpeedEdits] = useState({});
    const [speedResult, setSpeedResult] = useState(null);

    // The fleet's Factorio version. It belongs to the fleet rather than to the deployment, so
    // it is read and written here; the live tick/cross is the release-server check.
    const [version, setVersion] = useState("");
    const [versionState, setVersionState] = useState(null);
    const [versionCheck, setVersionCheck] = useState(null);
    const [applyingVersion, setApplyingVersion] = useState(false);
    const [versionResults, setVersionResults] = useState(null);

    // A server can be started on its own, which is what recovers a fleet where one of them
    // did not come up. The fleet Start button goes away as soon as anything is running.
    const [starting, setStarting] = useState(null);
    const [serverError, setServerError] = useState(null);

    // Loading an archive whose structure the fleet no longer has.
    const [pendingLoad, setPendingLoad] = useState(null);
    const [loadBusy, setLoadBusy] = useState(null);

    // External instances are not hosted, saved or controlled here. They are a map button, so
    // they are not rows on this page and do not count as a running world.
    const hosted = (board || []).filter(server => !server.external);

    const running = hosted.filter(server => server.running).length;

    useEffect(() => {
        saves.list().then(list => setArchives(list || [])).catch(() => setArchives([]));
    }, []);

    useEffect(() => {
        fleet.version()
            .then(data => {
                setVersionState(data);
                setVersion(data.version || "");
            })
            .catch(() => setVersionState(null));
    }, []);

    // Check the typed version as it changes. The manager answers from its own install or from
    // the release server; a pause between keystrokes is enough to not ask per character.
    useEffect(() => {
        const candidate = version.trim();

        if (!candidate) {
            setVersionCheck(null);
            return;
        }
        if (!/^\d+\.\d+\.\d+$/.test(candidate)) {
            setVersionCheck({state: "invalid"});
            return;
        }

        setVersionCheck({state: "checking"});
        let live = true;
        const timer = setTimeout(() => {
            fleet.checkVersion(candidate)
                .then(answer => {
                    if (!live) {
                        return;
                    }
                    setVersionCheck({
                        state: answer.exists ? "available" : "missing",
                        installed: answer.installed,
                    });
                })
                .catch(() => live && setVersionCheck({state: "error"}));
        }, 350);

        return () => {
            live = false;
            clearTimeout(timer);
        };
    }, [version]);

    const applyVersion = async () => {
        setApplyingVersion(true);
        setVersionResults(null);

        try {
            const answer = await fleet.setVersion(version.trim());
            const status = await fleet.version().catch(() => null);
            if (status) {
                setVersionState(status);
            }
            setVersionResults(answer.servers || {});
            window.flash(`The fleet is on Factorio ${answer.version}.`, "green");
        } catch (error) {
            setVersionResults({
                error: error && error.response ? String(error.response.data) : "the version did not change",
            });
        } finally {
            setApplyingVersion(false);
        }
    };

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
    //
    // Before an archive is loaded, it is compared with the fleet's current structure. A custom
    // world or surface in the save that is not in the settings has nowhere to go; the dialog
    // offers to restore the save's settings before loading, or to go ahead and lose them.
    const startWorld = async () => {
        if (target === "latest") {
            return act("start", () => fleet.start());
        }

        const detail = await saves.detail(target).catch(() => null);
        if (detail && detail.conflicts && detail.conflicts.length > 0) {
            setPendingLoad({name: target, conflicts: detail.conflicts});
            return;
        }
        return act(`load ${target}`, () => saves.load(target));
    };

    const loadPending = async useSettings => {
        const name = pendingLoad?.name;
        if (!name) {
            return;
        }

        setLoadBusy(useSettings ? "settings" : "anyway");
        try {
            if (useSettings) {
                await saves.applySettings(name);
            }
            await act(`load ${name}`, () => saves.load(name));
            setPendingLoad(null);
        } catch (error) {
            setResult({label: "load", error: error && error.response ? String(error.response.data) : "it did not finish"});
        } finally {
            setLoadBusy(null);
        }
    };

    const startServer = async id => {
        setStarting(id);
        setServerError(null);
        try {
            await nodes.start(id);
            window.flash(`${id} is starting.`, "green");
        } catch (error) {
            setServerError(`${id}: ${error && error.response ? String(error.response.data) : "it did not start"}`);
        } finally {
            setStarting(null);
        }
    };

    const answers = () => {
        if (!result) {
            return null;
        }
        if (result.error) {
            return <p className="mt-3 text-red font-bold">{result.error}</p>;
        }

        // A save answers with what each server did on the way out, a start with what each
        // server said. Both are a map of server to answer.
        const answer = result.answer || {};
        let servers = null;
        if (result.label === "start" || result.label === "force stop") {
            servers = answer;
        } else if (result.label.startsWith("load ")) {
            servers = answer.started || answer.restored;
        } else {
            servers = answer.stopped;
        }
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

    // What a row reads: the draft if somebody has typed in it, otherwise what the game last
    // reported.
    const speedOf = server => speedEdits[server.id] !== undefined
        ? speedEdits[server.id]
        : (server.speed === undefined || server.speed === null ? "" : String(server.speed));

    // Only what changed, and only where there is a game to change: a value that reads the same as
    // the board's is not a change, and a blank one is not a number.
    const changedSpeeds = () => {
        const out = {};
        hosted.forEach(server => {
            const draft = speedEdits[server.id];
            if (draft === undefined || String(draft).trim() === "") {
                return;
            }
            if (String(server.speed) === String(draft)) {
                return;
            }
            out[server.id] = Number(draft);
        });
        return out;
    };

    const applySpeeds = async () => {
        const speeds = changedSpeeds();
        if (Object.keys(speeds).length === 0) {
            return;
        }

        setBusy("speed");
        setSpeedResult(null);
        try {
            setSpeedResult({answer: await fleet.setSpeeds(speeds)});
            setSpeedEdits({});
        } catch (error) {
            setSpeedResult({error: error && error.response ? String(error.response.data) : "it did not finish"});
        } finally {
            setBusy("");
        }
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

            <Modal
                title="This save has settings the fleet no longer has"
                isOpen={pendingLoad !== null}
                content={
                    <>
                        <p className="mb-2">It contains:</p>
                        <ul className="mb-3 text-sm">
                            {(pendingLoad?.conflicts || []).map((conflict, index) => (
                                <li key={index}>
                                    {conflict.kind === "world"
                                        ? `custom world “${conflict.name}” (${conflict.id})`
                                        : conflict.kind === "mods"
                                            ? "a different mod set (the save was made with other mods)"
                                            : `custom surface “${conflict.surface}” on “${conflict.name}”`}
                                </li>
                            ))}
                        </ul>
                        <p className="mb-3 text-sm text-gray-light">
                            Loading it with the current settings can leave a custom world or surface
                            with nowhere to go, and a different mod set will refuse the world or desync
                            it. Use the save's settings to bring them back before loading.
                        </p>
                    </>
                }
                actions={
                    <>
                        <Button size="sm" className="mr-2" onClick={() => setPendingLoad(null)}>Cancel</Button>
                        <Button size="sm" type="danger" className="mr-2"
                                isLoading={loadBusy === "anyway"}
                                onClick={() => loadPending(false)}>Load anyway</Button>
                        <Button size="sm" type="success"
                                isLoading={loadBusy === "settings"}
                                onClick={() => loadPending(true)}>Use the settings and load</Button>
                    </>
                }
            />

            <Panel
                className="mb-6"
                title="Factorio Version"
                content={
                    !isAdmin
                        ? <p className="text-gray-light">Only an admin changes the fleet's version.</p>
                        : <>
                            <p className="mb-3 text-sm text-gray-light">
                                The manager and every hosted server use this build for conversions, audits
                                and game starts. Choosing one installs it in the manager and asks each server
                                to install it; a server that is running restarts on it.
                            </p>

                            <div className="flex flex-wrap items-center mb-2">
                                <input
                                    className="shadow appearance-none border py-1 px-2 text-black w-48 mr-3"
                                    value={version}
                                    placeholder="e.g. 2.1.23"
                                    onChange={event => setVersion(event.target.value)}/>

                                <span className="w-44 text-sm">
                                    {versionCheck?.state === "checking" &&
                                        <span className="text-gray-light">checking…</span>}
                                    {versionCheck?.state === "available" &&
                                        <span className="text-green">
                                            ✓ {versionCheck.installed ? "installed" : "release found"}
                                        </span>}
                                    {versionCheck?.state === "missing" &&
                                        <span className="text-red">✗ no such release</span>}
                                    {versionCheck?.state === "invalid" &&
                                        <span className="text-red">✗ not a version</span>}
                                    {versionCheck?.state === "error" &&
                                        <span className="text-orange">? could not check</span>}
                                </span>

                                <Button size="sm" type="success" isLoading={applyingVersion}
                                        isDisabled={versionCheck?.state !== "available"}
                                        onClick={applyVersion}>
                                    Use this version
                                </Button>
                            </div>

                            <p className="text-sm text-gray-light">
                                Current: {versionState?.version || "bundled build"}
                                {versionState?.version && !versionState.installed && " (installing on first use)"}
                            </p>

                            {versionResults &&
                                (versionResults.error
                                    ? <p className="mt-3 text-red font-bold">{versionResults.error}</p>
                                    : <div className="mt-3 text-sm">
                                        <div className="text-gray-light">version:</div>
                                        {Object.entries(versionResults).map(([server, said]) => (
                                            <div key={server}>
                                                <span className="text-gray-light">{server}: </span>{said}
                                            </div>
                                        ))}
                                    </div>)}
                        </>
                }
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
                    <>
                        <table className="w-full">
                            <thead>
                            <tr className="text-left py-1 text-gray-light">
                                <th className="pr-4">Server</th>
                                <th className="pr-4">Running</th>
                                <th className="pr-4">Address</th>
                                <th className="pr-4">Speed</th>
                                <th className="pr-4">UPS</th>
                                <th className="pr-4">Tick</th>
                                <th className="pr-4">Players</th>
                                <th className="pr-4">Actions</th>
                            </tr>
                            </thead>
                            <tbody>
                            {hosted.map(server => (
                                <tr key={server.id}>
                                    <td className="pr-4 py-1">{server.id}</td>
                                    <td className="pr-4 py-1">{server.running ? "yes" : "no"}</td>
                                    <td className="pr-4 py-1 text-gray-light">
                                        {server.dial_address || server.address || "—"}
                                    </td>
                                    <td className="pr-4 py-1">
                                        <input
                                            className="shadow appearance-none border py-1 px-2 text-black w-24 disabled:opacity-50"
                                            type="number" step="0.1" min="0.1" max="100"
                                            value={speedOf(server)}
                                            placeholder="1"
                                            disabled={!isAdmin}
                                            onChange={event => setSpeedEdits(current => ({
                                                ...current, [server.id]: event.target.value
                                            }))}/>
                                    </td>
                                    <td className="pr-4 py-1">
                                        {server.ups === undefined || server.ups === null ? "—" : Math.round(server.ups)}
                                    </td>
                                    <td className="pr-4 py-1 text-gray-light">{server.tick ?? "—"}</td>
                                    <td className="pr-4 py-1">
                                        {(server.players || []).length > 0
                                            ? (server.players || []).map(player => player.name).join(", ")
                                            : "—"}
                                    </td>
                                    <td className="pr-4 py-1">
                                        {!server.running &&
                                            <Button size="sm" isLoading={starting === server.id}
                                                    onClick={() => startServer(server.id)}>Start</Button>}
                                    </td>
                                </tr>
                            ))}
                            {hosted.length === 0 &&
                                <tr>
                                    <td colSpan={8} className="text-gray-light">No server has answered yet.</td>
                                </tr>}
                            </tbody>
                        </table>

                        {serverError &&
                            <p className="mt-3 text-red font-bold">{serverError}</p>}

                        {isAdmin &&
                            <div className="mt-4">
                                <Button size="sm" isLoading={busy === "speed"}
                                        isDisabled={Object.keys(changedSpeeds()).length === 0}
                                        onClick={applySpeeds}>
                                    Set{Object.keys(changedSpeeds()).length > 0
                                        ? ` ${Object.keys(changedSpeeds()).length} speed${Object.keys(changedSpeeds()).length === 1 ? "" : "s"}`
                                        : " speed"}
                                </Button>
                            </div>}

                        {speedResult &&
                            (speedResult.error
                                ? <p className="mt-3 text-red font-bold">{speedResult.error}</p>
                                : <div className="mt-3 text-sm">
                                    <div className="text-gray-light">set speed:</div>
                                    {Object.entries(speedResult.answer || {}).map(([server, said]) => (
                                        <div key={server}>
                                            <span className="text-gray-light">{server}: </span>{said}
                                        </div>
                                    ))}
                                </div>)}
                    </>
                }
            />
        </>
    );
};

export default Controls;
