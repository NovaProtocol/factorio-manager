import React, {useEffect, useState} from "react";
import {useParams} from "react-router-dom";
import Page from "../../components/Page";
import Panel from "../../components/Panel";
import Button from "../../components/Button";
import debugResource from "../../../api/resources/debug";
import {useFleet} from "../../context/FleetContext";
import {useProfile} from "../../context/ProfileContext";

const statusClass = status => {
    if (status === "ok") return "text-green";
    if (status === "warn") return "text-orange";
    return "text-red";
};

const Debug = () => {
    const {name} = useParams();
    const {active} = useProfile();
    const fleet = useFleet();
    const [state, setState] = useState(null);
    const [error, setError] = useState(null);
    const [busy, setBusy] = useState("");
    const [result, setResult] = useState(null);

    const load = async () => {
        try {
            setState(await debugResource.state(name));
            setError(null);
        } catch (err) {
            setError(err?.response?.data || "Could not load the debug state.");
        }
    };

    useEffect(() => {
        load();
    }, [name]);

    const setMode = async enabled => {
        setBusy("mode");
        setError(null);
        try {
            await debugResource.setMode(name, enabled);
            await load();
        } catch (err) {
            setError(err?.response?.data || "The debug mode did not change.");
        } finally {
            setBusy("");
        }
    };

    const runAction = async action => {
        setBusy(action);
        setError(null);
        setResult(null);
        try {
            setResult(await debugResource.runAction(name, action));
        } catch (err) {
            setError(err?.response?.data || "The debug action did not finish.");
        } finally {
            setBusy("");
        }
    };

    const runLedger = async action => {
        setBusy(action);
        setError(null);
        setResult(null);
        try {
            const started = await debugResource.run("ledger", action);
            setResult(started);

            if (action === "rebuild" && started.status === "warn") {
                let current = started;
                while (current.status === "warn") {
                    await new Promise(resolve => setTimeout(resolve, 2000));
                    current = await debugResource.ledgerStatus();
                    setResult(current);
                }
            }
        } catch (err) {
            setError(err?.response?.data || "The ledger action did not finish.");
        } finally {
            setBusy("");
        }
    };

    if (!state && !error) {
        return <Page title="Debug"><p className="text-gray-light">Loading debug state…</p></Page>;
    }

    const debugOn = state?.debug_mode === true;
    const single = state?.type === "single";
    const ledgerCheck = state?.checks?.find(check => check.id === "ledger");

    return (
        <Page title="Debug" description="Optional operator tools backed by the server manager debug mod.">
            {error && <p className="mb-4 text-red-light">{error}</p>}

            <Panel
                title="Debug mode"
                description="The debug mod is installed but disabled unless this is on."
                content={
                    <>
                        <div className="flex flex-wrap items-center gap-3">
                            <span className={`font-bold ${debugOn ? "text-green" : "text-gray-light"}`}>
                                {debugOn ? "Debug mode is ON" : "Debug mode is OFF"}
                            </span>
                            <Button size="sm" type={debugOn ? "danger" : "success"}
                                    isLoading={busy === "mode"}
                                    isDisabled={busy !== "" || fleet.anyRunning}
                                    onClick={() => setMode(!debugOn)}>
                                {debugOn ? "Disable debug mode" : "Enable debug mode"}
                            </Button>
                        </div>
                        <p className="hint mt-3">
                            {fleet.anyRunning
                                ? "Stop every server before changing debug mode."
                                : "The switch is available while the profile is stopped. Turning it on enables the debug mod for this profile; turning it off disables it."}
                        </p>
                        {single && <p className="hint mt-1">
                            This Solo profile can use the same debug channel; fleet-only actions are hidden.
                        </p>}
                    </>
                }
            />

            {state?.actions?.length > 0 && (
                <Panel
                    title="Debug actions"
                    description="Manager-owned actions. The debug mod is the execution/operator channel; it does not contain these project-specific workflows."
                    content={
                        <>
                            {state.actions.map(action => (
                                <div key={action.id} className="border border-gray-light p-4 mb-3">
                                    <p className="text-dirty-white font-bold">{action.name}</p>
                                    <p className="hint mt-1">{action.description}</p>
                                    <div className="mt-3">
                                        <Button size="sm" type="success"
                                                isLoading={busy === action.id}
                                                isDisabled={busy !== "" || !debugOn || !fleet.allRunning}
                                                onClick={() => runAction(action.id)}>
                                            Run {action.name}
                                        </Button>
                                    </div>
                                </div>
                            ))}
                            <p className="hint">
                                {!debugOn
                                    ? "Enable debug mode first."
                                    : fleet.allRunning
                                        ? "All fleet servers are running."
                                        : "Start every fleet server before running a full connector sync."}
                            </p>
                        </>
                    }
                />
            )}

            {ledgerCheck && (
                <Panel
                    title={ledgerCheck.name}
                    description={ledgerCheck.description}
                    content={
                        <>
                            <div className="flex flex-wrap gap-2">
                                <Button size="sm"
                                        isLoading={busy === "check"}
                                        isDisabled={busy !== "" || fleet.anyRunning}
                                        onClick={() => runLedger("check")}>
                                    Check
                                </Button>
                                <Button size="sm" type="success"
                                        isLoading={busy === "rebuild"}
                                        isDisabled={busy !== "" || fleet.anyRunning}
                                        onClick={() => runLedger("rebuild")}>
                                    Rebuild
                                </Button>
                            </div>
                            <p className="hint mt-3">
                                {fleet.anyRunning
                                    ? "Stop the profile before checking or rebuilding the ledger."
                                    : `Active profile: ${active?.name || "none"}.`}
                            </p>
                        </>
                    }
                />
            )}

            {result && (
                <Panel title="Result" content={
                    <div className="bg-black bg-opacity-20 p-4">
                        {result.status && (
                            <div className="flex flex-wrap items-center gap-3">
                                <span className={`font-bold ${statusClass(result.status)}`}>
                                    {result.status.toUpperCase()}
                                </span>
                                <span className="text-dirty-white">{result.summary}</span>
                            </div>
                        )}
                        {result.details?.length > 0 && (
                            <ul className="mt-3 max-h-72 space-y-1 overflow-y-auto text-sm text-gray-light">
                                {result.details.map((detail, index) => <li key={index} className="whitespace-pre-wrap">{detail}</li>)}
                            </ul>
                        )}
                        {result.action && (
                            <pre className="mt-3 max-h-72 overflow-y-auto text-xs text-gray-light whitespace-pre-wrap">
                                {JSON.stringify(result, null, 2)}
                            </pre>
                        )}
                    </div>
                }/>
            )}

            {!single && !ledgerCheck && debugOn && <p className="hint">No ledger check is available for this profile.</p>}
        </Page>
    );
};

export default Debug;
