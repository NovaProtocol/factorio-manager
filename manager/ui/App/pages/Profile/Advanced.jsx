import React, {useEffect, useState} from "react";
import Panel from "../../components/Panel";
import Button from "../../components/Button";
import Field from "../../components/Field";
import DataTable from "../../components/DataTable";
import Addresses from "../../views/ServerSettings/components/Addresses";
import fleetResource from "../../../api/resources/fleet";
import {useFleet} from "../../context/FleetContext";
import {useProfile} from "../../context/ProfileContext";

const Advanced = () => {
    const fleet = useFleet();
    const {active} = useProfile();
    const single = active?.type === "single";
    const hosted = single ? fleet.hosted.filter(server => server.id === "nauvis") : fleet.hosted;
    const [version, setVersion] = useState("");
    const [versionState, setVersionState] = useState(null);
    const [versionCheck, setVersionCheck] = useState(null);
    const [versionResults, setVersionResults] = useState(null);
    const [versionBusy, setVersionBusy] = useState(false);

    const [speeds, setSpeeds] = useState({});
    const [speedBusy, setSpeedBusy] = useState(false);
    const [speedResult, setSpeedResult] = useState(null);

    useEffect(() => {
        fleetResource.version()
            .then(data => {
                setVersionState(data);
                setVersion(data.version || "");
            })
            .catch(() => setVersionState(null));
    }, []);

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
            fleetResource.checkVersion(candidate)
                .then(answer => live && setVersionCheck({
                    state: answer.exists ? "available" : "missing",
                    installed: answer.installed,
                }))
                .catch(() => live && setVersionCheck({state: "error"}));
        }, 350);
        return () => {
            live = false;
            clearTimeout(timer);
        };
    }, [version]);

    const applyVersion = async () => {
        setVersionBusy(true);
        setVersionResults(null);
        try {
            const answer = await fleetResource.setVersion(version.trim());
            setVersionResults(answer.servers || {});
            setVersionState(await fleetResource.version());
            await fleet.refresh();
            window.flash(`The fleet is on Factorio ${answer.version}.`, "green");
        } catch (error) {
            setVersionResults({error: error?.response?.data || "the version did not change"});
        } finally {
            setVersionBusy(false);
        }
    };

    const displaySpeed = value => {
        if (value === undefined || value === null) {
            return "";
        }
        const numeric = Number(value);
        return Number.isFinite(numeric) ? String(Number(numeric.toFixed(3))) : String(value);
    };
    const draft = server => speeds[server.id] !== undefined
        ? speeds[server.id]
        : displaySpeed(server.speed);

    const applySpeeds = async () => {
        const changed = {};
        hosted.forEach(server => {
            const value = speeds[server.id];
            if (value === undefined || String(value).trim() === "" || String(server.speed) === String(value)) {
                return;
            }
            changed[server.id] = Number(value);
        });
        if (Object.keys(changed).length === 0) {
            return;
        }

        setSpeedBusy(true);
        setSpeedResult(null);
        try {
            setSpeedResult({answer: await fleetResource.setSpeeds(changed)});
            setSpeeds({});
        } catch (error) {
            setSpeedResult({error: error?.response?.data || "it did not finish"});
        } finally {
            setSpeedBusy(false);
        }
    };

    const changedCount = hosted.filter(server => {
        const value = speeds[server.id];
        return value !== undefined && String(value).trim() !== "" && String(server.speed) !== String(value);
    }).length;

    return (
        <>
            <Panel
                title="Factorio version"
                description={single
                    ? "The build this world runs."
                    : "The build the manager and every hosted server use."}
                content={
                    <>
                        <div className="flex flex-wrap items-end gap-3">
                            <Field label="Version">
                                <input className="form-control w-48" value={version}
                                       placeholder="e.g. 2.1.23"
                                       onChange={event => setVersion(event.target.value)}/>
                            </Field>
                            <p className="hint pb-2 w-44">
                                {versionCheck?.state === "checking" && "checking…"}
                                {versionCheck?.state === "available" && (
                                    <span className="text-green">✓ {versionCheck.installed ? "installed" : "release found"}</span>
                                )}
                                {versionCheck?.state === "missing" && <span className="text-red">✗ no such release</span>}
                                {versionCheck?.state === "invalid" && <span className="text-red">✗ not a version</span>}
                                {versionCheck?.state === "error" && <span className="text-orange">? could not check</span>}
                            </p>
                            <Button size="sm" type="success" isLoading={versionBusy}
                                    isDisabled={versionCheck?.state !== "available"}
                                    onClick={applyVersion}>Use this version</Button>
                        </div>
                        <p className="hint mt-2">
                            Current: {versionState?.version || "bundled build"}
                            {versionState?.version && !versionState.installed && " (installing on first use)"}
                        </p>
                        {versionResults && (versionResults.error
                            ? <p className="mt-3 text-red">{versionResults.error}</p>
                            : <div className="mt-3 text-sm">
                                {Object.entries(versionResults).map(([server, said]) => (
                                    <div key={server}><span className="text-gray-light">{server}: </span>{said}</div>
                                ))}
                            </div>)}
                    </>
                }
            />

            <Panel
                title="Simulation speed"
                description={single
                    ? "The speed of this world's one running game."
                    : "Per server, because each running game pays for its own."}
                flush={true}
                content={
                    <DataTable
                        columns={[
                            {
                                key: "id", label: single ? "World" : "Server",
                                render: server => single ? "World" : server.id,
                            },
                            {
                                key: "speed", label: "Speed", align: "right", render: server => (
                                    <input className="form-control w-24 text-black" type="number" step="0.1"
                                           min="0.1" max="100" value={draft(server)}
                                           onChange={event => setSpeeds(current => ({...current, [server.id]: event.target.value}))}/>
                                ),
                            },
                        ]}
                        rows={hosted}
                        rowKey={server => server.id}
                        empty="No server has answered yet."
                    />
                }
                actions={
                    <>
                        <Button size="sm" isLoading={speedBusy} isDisabled={changedCount === 0}
                                onClick={applySpeeds}>
                            Set {changedCount || ""} speed{single || changedCount === 1 ? "" : "s"}
                        </Button>
                        {speedResult?.error && <span className="ml-3 text-red">{speedResult.error}</span>}
                        {speedResult?.answer && (
                            <span className="ml-3 text-sm text-gray-light">
                                {Object.entries(speedResult.answer).map(([id, said]) => `${id}: ${said}`).join(" · ")}
                            </span>
                        )}
                    </>
                }
            />

            <Addresses single={single}/>
        </>
    );
};

export default Advanced;
