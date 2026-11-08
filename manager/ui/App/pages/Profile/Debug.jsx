import React, {useEffect, useState} from "react";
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
    const {active} = useProfile();
    const fleet = useFleet();
    const [check, setCheck] = useState(null);
    const [result, setResult] = useState(null);
    const [busy, setBusy] = useState("");
    const [error, setError] = useState(null);

    useEffect(() => {
        debugResource.checks()
            .then(checks => setCheck(Array.isArray(checks) ? checks[0] || null : null))
            .catch(err => setError(err?.response?.data || "Could not load the ledger check."));
    }, []);

    const run = async action => {
        setBusy(action);
        setError(null);
        try {
            setResult(await debugResource.run("ledger", action));
        } catch (err) {
            setError(err?.response?.data || "The ledger action did not finish.");
        } finally {
            setBusy("");
        }
    };

    return (
        <Page title="Debug" description="The connector ledger used by startup and runtime sync.">
            {check && (
                <Panel
                    title={check.name}
                    description={check.description}
                    content={
                        <>
                            {error && <p className="mb-4 text-red">{error}</p>}
                            <div className="flex flex-wrap gap-2">
                                <Button size="sm"
                                        isLoading={busy === "check"}
                                        isDisabled={busy !== "" || fleet.anyRunning}
                                        onClick={() => run("check")}>
                                    Check
                                </Button>
                                <Button size="sm" type="success"
                                        isLoading={busy === "rebuild"}
                                        isDisabled={busy !== "" || fleet.anyRunning}
                                        onClick={() => run("rebuild")}>
                                    Rebuild
                                </Button>
                            </div>
                            <p className="hint mt-3">
                                {fleet.anyRunning
                                    ? "Stop the profile before checking or rebuilding the ledger."
                                    : `Active profile: ${active?.name || "none"}.`}
                            </p>
                            {result && (
                                <div className="mt-4 bg-black bg-opacity-20 p-4">
                                    <div className="flex flex-wrap items-center gap-3">
                                        <span className={`font-bold ${statusClass(result.status)}`}>
                                            {result.status.toUpperCase()}
                                        </span>
                                        <span className="text-dirty-white">{result.summary}</span>
                                    </div>
                                    {result.details?.length > 0 && (
                                        <ul className="mt-3 space-y-1 text-sm text-gray-light">
                                            {result.details.map((detail, index) => (
                                                <li key={index}>{detail}</li>
                                            ))}
                                        </ul>
                                    )}
                                </div>
                            )}
                        </>
                    }
                />
            )}
            {!check && !error && <p className="text-gray-light">Loading the ledger check…</p>}
        </Page>
    );
};

export default Debug;
