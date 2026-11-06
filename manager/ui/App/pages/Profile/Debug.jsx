import React, {useEffect, useState} from "react";
import Page from "../../components/Page";
import Panel from "../../components/Panel";
import Button from "../../components/Button";
import debugResource from "../../../api/resources/debug";
import {useProfile} from "../../context/ProfileContext";

const scopeLabel = scope => {
    if (scope.includes("both")) return "Both";
    return scope.map(value => value === "multi" ? "Multi Server" : "Single Server").join(" / ");
};

const statusClass = status => {
    if (status === "ok") return "text-green";
    if (status === "warn") return "text-orange";
    if (status === "not-applicable") return "text-gray-light";
    return "text-red";
};

const Debug = () => {
    const {active} = useProfile();
    const [checks, setChecks] = useState([]);
    const [results, setResults] = useState({});
    const [busy, setBusy] = useState("");
    const [error, setError] = useState(null);

    useEffect(() => {
        debugResource.checks()
            .then(setChecks)
            .catch(err => setError(err?.response?.data || "Could not load debug checks."));
    }, []);

    const run = async (check, fix) => {
        setBusy(`${check}:${fix}`);
        setError(null);
        try {
            const result = await debugResource.run(check, fix);
            setResults(current => ({...current, [check]: result}));
        } catch (err) {
            setError(err?.response?.data || "The check did not finish.");
        } finally {
            setBusy("");
        }
    };

    return (
        <Page title="Debug" description="Checks use the same reads and plan as a fleet start.">
            <Panel
                title="Diagnostics"
                description={`Active profile: ${active?.name || "none"} (${active?.type === "single" ? "Single Server" : "Multi Server"}). Checks are admin-only.`}
                content={
                    <>
                        {error && <p className="mb-4 text-red">{error}</p>}
                        <div className="space-y-10">
                            {checks.map(check => {
                                const result = results[check.id];
                                return (
                                    <div key={check.id} className="border-b border-gray-light pb-8 last:border-0 last:pb-0">
                                        <div className="flex flex-wrap items-start justify-between gap-4">
                                            <div className="max-w-3xl">
                                                <div className="flex flex-wrap items-center gap-3">
                                                    <h3 className="text-xl font-bold text-dirty-white">{check.name}</h3>
                                                    <span className="text-xs uppercase tracking-wide text-gray-light">
                                                        {scopeLabel(check.scope)}
                                                    </span>
                                                </div>
                                                <p className="hint mt-1">{check.description}</p>
                                            </div>
                                            <div className="flex flex-wrap gap-2">
                                                <Button size="sm" isLoading={busy === `${check.id}:false`}
                                                        isDisabled={busy !== ""}
                                                        onClick={() => run(check.id, false)}>
                                                    Check
                                                </Button>
                                                {check.fixable && (
                                                    <Button size="sm" type="success"
                                                            isLoading={busy === `${check.id}:true`}
                                                            isDisabled={busy !== ""}
                                                            onClick={() => run(check.id, true)}>
                                                        Check and fix
                                                    </Button>
                                                )}
                                            </div>
                                        </div>

                                        {result && (
                                            <div className="mt-4 bg-black bg-opacity-20 p-4">
                                                <div className="flex flex-wrap items-center gap-3">
                                                    <span className={`font-bold ${statusClass(result.status)}`}>
                                                        {result.status.toUpperCase()}
                                                    </span>
                                                    <span className="text-dirty-white">{result.summary}</span>
                                                    <span className="hint">{result.fixed ? "fix applied" : "read-only"}</span>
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
                                    </div>
                                );
                            })}
                        </div>
                    </>
                }
            />
        </Page>
    );
};

export default Debug;
