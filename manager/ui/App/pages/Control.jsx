import React, {useEffect, useState} from "react";
import Page from "../components/Page";
import Panel from "../components/Panel";
import Button from "../components/Button";
import ConfirmDialog from "../components/ConfirmDialog";
import StatusBadge, {toneFor} from "../components/StatusBadge";
import {useFleet} from "../context/FleetContext";
import {useProfile} from "../context/ProfileContext";
import {useAuth} from "../context/AuthContext";
import controlResource from "../../api/resources/control";

const Control = () => {
    const fleet = useFleet();
    const {active} = useProfile();
    const {user} = useAuth();
    const isAdmin = user?.role === "admin";

    const [status, setStatus] = useState(null);
    const [busy, setBusy] = useState("");
    const [result, setResult] = useState(null);
    const [confirmKill, setConfirmKill] = useState(false);
    const [now, setNow] = useState(Date.now());
    const [readAt, setReadAt] = useState(Date.now());

    const load = async () => {
        try {
            setStatus(await controlResource.status());
            setReadAt(Date.now());
        } catch (error) {
            setStatus(null);
        }
    };

    useEffect(() => {
        load();
        const timer = setInterval(load, 3000);
        return () => clearInterval(timer);
    }, []);

    useEffect(() => {
        const timer = setInterval(() => setNow(Date.now()), 1000);
        return () => clearInterval(timer);
    }, []);

    const elapsed = () => {
        if (!status?.save?.seconds_since_save) {
            return "00:00:00";
        }
        const seconds = Math.max(0, Math.floor(status.save.seconds_since_save + (now - readAt) / 1000));
        const pad = value => String(value).padStart(2, "0");
        return `${pad(Math.floor(seconds / 3600))}:${pad(Math.floor(seconds / 60) % 60)}:${pad(seconds % 60)}`;
    };

    const act = async (label, action) => {
        setBusy(label);
        setResult(null);
        try {
            setResult({label, answer: await action()});
            await Promise.all([load(), fleet.refresh()]);
        } catch (error) {
            setResult({label, error: error?.response?.data || "it did not finish"});
        } finally {
            setBusy("");
        }
    };

    const state = status?.state || "no-profile";
    const running = (status?.servers || []).some(server => server.running);
    const canStart = isAdmin && !!active && (state === "stopped" || state === "crashed");
    const memory = status?.memory || {};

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

    return (
        <Page title="Control" description="Start, save and stop the whole world. This is the only start surface.">
            <Panel
                title="World"
                description={active ? `Profile: ${active.name}` : "No profile selected"}
                content={
                    <>
                        <div className="flex flex-wrap items-center gap-3 mb-5">
                            <StatusBadge tone={toneFor(state)}>
                                Status: {status?.label || "No profile selected"}
                            </StatusBadge>
                            <span className="hint">{status?.detail || "Waiting for the manager…"}</span>
                        </div>

                        <div className="flex flex-wrap items-center gap-3">
                            {!running && (
                                <Button type={canStart ? "success" : undefined} isLoading={busy === "start"}
                                        isDisabled={!canStart}
                                        onClick={() => act("start", () => controlResource.start(active?.name))}>
                                    Start
                                </Button>
                            )}
                            {!active && (
                                <span className="hint">Select a profile in the header before starting.</span>
                            )}
                            {running && isAdmin && (
                                <>
                                    <Button isLoading={busy === "save"}
                                            onClick={() => act("manual save", () => controlResource.save())}>
                                        Manual save
                                    </Button>
                                    <Button isLoading={busy === "save-and-stop"}
                                            onClick={() => act("save and stop", () => controlResource.saveAndStop())}>
                                        Save and stop
                                    </Button>
                                    <Button type="danger" isLoading={busy === "kill"}
                                            onClick={() => setConfirmKill(true)}>
                                        Force stop
                                    </Button>
                                </>
                            )}
                        </div>

                        {state !== "converting" && (
                            <p className="mt-4">
                                Time since last save: <span className="text-dirty-white">{elapsed()}</span>
                                {status?.save?.running && <span className="ml-2 text-orange">saving now …</span>}
                            </p>
                        )}
                        {state === "converting" && (
                            <p className="mt-4 text-orange">
                                The manager is converting this profile. Start and save are unavailable until it finishes.
                            </p>
                        )}
                        {answers()}
                    </>
                }
            />

            <Panel
                title="Memory"
                description="Host memory shared by the manager and every running Factorio instance."
                content={
                    <>
                        <div className="grid gap-4 md:grid-cols-4">
                            <div>
                                <p className="text-sm text-gray-light">Total</p>
                                <p className="text-xl text-dirty-white">{Math.round(memory.total_mib || 0)} MiB</p>
                            </div>
                            <div>
                                <p className="text-sm text-gray-light">Used</p>
                                <p className="text-xl text-dirty-white">{Math.round(memory.used_mib || 0)} MiB</p>
                            </div>
                            <div>
                                <p className="text-sm text-gray-light">Available</p>
                                <p className="text-xl text-dirty-white">{Math.round(memory.available_mib || 0)} MiB</p>
                            </div>
                            <div>
                                <p className="text-sm text-gray-light">Used</p>
                                <p className="text-xl text-orange">{Math.round(memory.percent || 0)}%</p>
                            </div>
                        </div>
                        <div className="mt-4 h-2 bg-gray-dark">
                            <div className="h-2 bg-orange" style={{width: `${Math.min(100, memory.percent || 0)}%`}}/>
                        </div>
                    </>
                }
            />

            <ConfirmDialog
                title="Force stop the world?"
                confirmLabel="Force stop"
                isOpen={confirmKill}
                close={() => setConfirmKill(false)}
                onSuccess={() => act("force stop", () => controlResource.kill())}
                content={<p>
                    Every server is killed on the spot and nothing is saved: everything since the
                    last save is lost.
                </p>}
            />
        </Page>
    );
};

export default Control;
