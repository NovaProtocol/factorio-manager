import React, {useEffect, useState} from "react";
import {Link, useParams} from "react-router-dom";
import Panel from "../../components/Panel";
import Button from "../../components/Button";
import DataTable from "../../components/DataTable";
import {Loading} from "../../components/Feedback";
import ledgerResource from "../../../api/resources/ledger";

const statusClass = status => {
    if (status === "ok") return "text-green";
    if (status === "warn") return "text-orange";
    return "text-red";
};

const size = bytes => {
    if (!bytes) return "—";
    if (bytes > 1 << 30) return `${(bytes / (1 << 30)).toFixed(1)} GB`;
    if (bytes > 1 << 20) return `${(bytes / (1 << 20)).toFixed(1)} MB`;
    return `${Math.round(bytes / 1024)} KB`;
};

const count = value => (value || 0).toLocaleString();

const Ledger = () => {
    const {name} = useParams();
    const [data, setData] = useState(null);
    const [error, setError] = useState(null);
    const [loading, setLoading] = useState(false);

    const load = async () => {
        setLoading(true);
        setError(null);
        try {
            setData(await ledgerResource.overview(name));
        } catch (err) {
            setError(err?.response?.data || "Could not read the ledger.");
        } finally {
            setLoading(false);
        }
    };

    useEffect(() => {
        load();
    }, [name]);

    if (!data && !error) {
        return <Panel title="Ledger" content={<Loading label="Reading the ledger…"/>}/>;
    }
    if (error) {
        return <Panel title="Ledger" content={<p className="text-red-light">{error}</p>}/>;
    }

    const rows = data.planets || [];
    const missing = data.archives?.missing || [];

    return (
        <>
            <Panel
                title="Ledger"
                description="The manager's durable picture of every connector hub: cargo, requests and layout, keyed by item and quality."
                actions={<Button size="sm" onClick={load} isLoading={loading}>Refresh</Button>}
                content={
                    <>
                        <div className="grid gap-4 md:grid-cols-3">
                            <div>
                                <p className="text-sm text-gray-light">Status</p>
                                <p className={`font-bold ${statusClass(data.status)}`}>
                                    {(data.status || "unknown").toUpperCase()}
                                </p>
                            </div>
                            <div>
                                <p className="text-sm text-gray-light">Size</p>
                                <p className="text-dirty-white">
                                    {data.exists ? size(data.size_bytes) : "Not created"}
                                    {data.wal_bytes > 0 && <span className="ml-2 text-xs text-gray-light">includes WAL</span>}
                                </p>
                            </div>
                            <div>
                                <p className="text-sm text-gray-light">Schema / updated</p>
                                <p className="text-dirty-white">
                                    {data.schema || "—"} · {data.updated_at ? new Date(data.updated_at).toLocaleString() : "—"}
                                </p>
                            </div>
                            <div className="md:col-span-3">
                                <p className="text-sm text-gray-light">Database</p>
                                <p className="text-dirty-white break-all"><code>{data.path}</code></p>
                            </div>
                        </div>
                        {data.summary && <p className="mt-4 text-dirty-white">{data.summary}</p>}
                        {!data.exists && (
                            <p className="mt-3 hint">
                                The ledger is created by a Multi Server rebuild. Open <Link className="underline"
                                                                                           to={`/profile/${name}/debug`}>Debug</Link> to
                                rebuild it.
                            </p>
                        )}
                    </>
                }
            />

            <Panel
                title="Planets"
                description="Cargo and request rows currently held for each planet. Cargo units are the sum of the planet and space sides."
                flush={true}
                content={
                    <DataTable
                        columns={[
                            {key: "planet", label: "Planet"},
                            {key: "planet_exists", label: "Planet side", render: row => row.planet_exists ? "present" : "missing"},
                            {key: "space_exists", label: "Space side", render: row => row.space_exists ? "present" : "missing"},
                            {key: "cargo_rows", label: "Cargo rows", align: "right", render: row => count(row.cargo_rows)},
                            {key: "cargo_units", label: "Cargo units", align: "right", render: row => count(row.cargo_units)},
                            {key: "request_rows", label: "Requests", align: "right", render: row => count(row.request_rows)},
                            {key: "layout_rows", label: "Layout", align: "right", render: row => count(row.layout_rows)},
                            {key: "revision", label: "Revision", align: "right", render: row => count(row.revision)},
                            {
                                key: "updated_at", label: "Updated",
                                render: row => row.updated_at ? new Date(row.updated_at).toLocaleString() : "—",
                            },
                        ]}
                        rows={rows}
                        rowKey={row => row.planet}
                        empty="No planets have a ledger yet."
                    />
                }
            />

            <Panel
                title="Fleet archives"
                description="Every fleet archive should carry its own ledger. A missing ledger means restoring that archive cannot rewind the connector state."
                content={
                    <>
                        <p className="text-dirty-white">
                            {data.archives?.checked || 0} archive(s) checked, {missing.length} missing a ledger.
                        </p>
                        {missing.length > 0 ? (
                            <ul className="mt-3 space-y-1 text-sm text-gray-light">
                                {missing.map(archive => <li key={archive}>{archive}</li>)}
                            </ul>
                        ) : (
                            <p className="mt-3 text-green">Every checked archive contains a ledger.</p>
                        )}
                    </>
                }
            />
        </>
    );
};

export default Ledger;
