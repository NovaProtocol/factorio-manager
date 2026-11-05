import React, {useEffect, useState} from "react";
import Page from "../components/Page";
import Panel from "../components/Panel";
import Button from "../components/Button";
import ConfirmDialog from "../components/ConfirmDialog";
import DataTable from "../components/DataTable";
import StatusBadge from "../components/StatusBadge";
import {useFleet} from "../context/FleetContext";
import {useProfile} from "../context/ProfileContext";
import {useAuth} from "../context/AuthContext";
import fleetResource from "../../api/resources/fleet";
import nodesResource from "../../api/resources/nodes";

const Control = () => {
    const fleet = useFleet();
    const {active} = useProfile();
    const {user} = useAuth();
    const isAdmin = user?.role === "admin";

    const [busy, setBusy] = useState("");
    const [result, setResult] = useState(null);
    const [confirm, setConfirm] = useState(null);
    const [saveState, setSaveState] = useState(null);
    const [readAt, setReadAt] = useState(Date.now());
    const [now, setNow] = useState(Date.now());
    const [starting, setStarting] = useState(null);

    useEffect(() => {
        const poll = () => fleetResource.saveStatus()
            .then(state => {
                setSaveState(state);
                setReadAt(Date.now());
            })
            .catch(() => setSaveState(null));
        poll();
        const timer = setInterval(poll, 5000);
        return () => clearInterval(timer);
    }, []);

    useEffect(() => {
        const timer = setInterval(() => setNow(Date.now()), 1000);
        return () => clearInterval(timer);
    }, []);

    const elapsed = () => {
        if (!fleet.anyRunning) {
            return "00:00:00";
        }
        const base = saveState?.seconds_since_save || 0;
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
            await fleet.refresh();
        } catch (error) {
            setResult({label, error: error?.response?.data || "it did not finish"});
        } finally {
            setBusy("");
            fleetResource.saveStatus().then(setSaveState).catch(() => setSaveState(null));
        }
    };

    const startServer = async id => {
        setStarting(id);
        try {
            await nodesResource.start(id);
            await fleet.refresh();
            window.flash(`${id} is starting.`, "green");
        } catch (error) {
            setResult({label: id, error: error?.response?.data || "it did not start"});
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
        const answer = result.answer || {};
        const perServer = answer.stopped || answer.started || answer;
        return (
            <div className="mt-3 text-sm">
                <div className="text-gray-light">{result.label}:</div>
                {Object.entries(perServer).map(([server, said]) => (
                    <div key={server}>
                        <span className="text-gray-light">{server}: </span>
                        <span className={said === "ok" ? "" : "text-red-light"}>
                            {typeof said === "object" ? JSON.stringify(said) : String(said)}
                        </span>
                    </div>
                ))}
            </div>
        );
    };

    const columns = [
        {key: "id", label: "Server"},
        {
            key: "running", label: "State",
            render: server => <StatusBadge tone={server.running ? "running" : "stopped"}>
                {server.running ? "running" : "stopped"}
            </StatusBadge>,
        },
        {key: "players", label: "Players", render: server => (server.players || []).length || "—"},
        {key: "ups", label: "UPS", align: "right", render: server => server.ups == null ? "—" : Math.round(server.ups)},
        {key: "tick", label: "Tick", align: "right", render: server => server.tick ?? "—"},
        {key: "address", label: "Address", render: server => server.dial_address || server.address || "—"},
        {
            key: "action", label: "", align: "right",
            render: server => (!server.running && isAdmin)
                ? <Button size="sm" isLoading={starting === server.id}
                          onClick={() => startServer(server.id)}>Start</Button>
                : null,
        },
    ];

    return (
        <Page title="Control" description="Start, save, and stop the whole world.">
            <ConfirmDialog
                title="Force stop the world?"
                confirmLabel="Force stop"
                isOpen={confirm === "stop"}
                close={() => setConfirm(null)}
                onSuccess={() => act("force stop", () => fleetResource.kill())}
                content={<p>
                    Every server is killed on the spot and nothing is saved: everything since the
                    last save is lost.
                </p>}
            />

            <Panel
                title="The world"
                description={active ? `Profile: ${active.name}` : "No active profile"}
                content={
                    <>
                        <div className="flex flex-wrap items-center gap-3">
                            {fleet.anyRunning ? (
                                <>
                                    <Button isLoading={busy === "save and stop"}
                                            onClick={() => act("save and stop", () => fleetResource.saveAndStop())}>
                                        Save and stop
                                    </Button>
                                    <Button isLoading={busy === "manual save"}
                                            onClick={() => act("manual save", () => fleetResource.saveNow())}>
                                        Manual save
                                    </Button>
                                    <Button type="danger" isLoading={busy === "force stop"}
                                            onClick={() => setConfirm("stop")}>
                                        Force stop
                                    </Button>
                                </>
                            ) : (
                                <Button type="success" isLoading={busy === "start"}
                                        isDisabled={!isAdmin || fleet.hosted.length === 0}
                                        onClick={() => act("start", () => fleetResource.start())}>
                                    Start
                                </Button>
                            )}
                        </div>

                        <p className="mt-4">
                            Time since last save: <span className="text-dirty-white">{elapsed()}</span>
                            {saveState?.running && <span className="ml-2 text-orange">saving now …</span>}
                        </p>
                        {answers()}
                    </>
                }
            />

            <Panel title="Servers" flush={true}
                   content={<DataTable columns={columns}
                                       rows={fleet.hosted}
                                       rowKey={server => server.id}
                                       empty="No server has answered yet."/>}/>
        </Page>
    );
};

export default Control;
