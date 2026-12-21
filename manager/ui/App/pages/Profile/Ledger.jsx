import React, {useEffect, useState} from "react";
import {Link, useParams} from "react-router-dom";
import Panel from "../../components/Panel";
import Button from "../../components/Button";
import {Loading} from "../../components/Feedback";
import ledgerResource from "../../../api/resources/ledger";

const statusClass = status => {
    if (status === "ok") return "text-green";
    if (status === "warn") return "text-orange";
    return "text-red";
};

const size = bytes => {
    if (!bytes) return "n/a";
    if (bytes > 1 << 30) return `${(bytes / (1 << 30)).toFixed(1)} GB`;
    if (bytes > 1 << 20) return `${(bytes / (1 << 20)).toFixed(1)} MB`;
    return `${Math.round(bytes / 1024)} KB`;
};

const count = value => (value || 0).toLocaleString();

const ItemIcon = ({item, className = "h-6 w-6"}) => {
    const [failed, setFailed] = useState(false);
    if (failed) {
        return <span className={`inline-flex ${className} items-center justify-center border border-gray-light text-[10px] text-gray-light`}>
            {item.slice(0, 2).toUpperCase()}
        </span>;
    }
    return <img className={`${className} object-contain`} style={{imageRendering: "pixelated"}}
                src={`/api/fleet/platforms/icon?item=${encodeURIComponent(item)}`}
                alt="" onError={() => setFailed(true)}/>;
};

const Ledger = () => {
    const {name} = useParams();
    const [data, setData] = useState(null);
    const [error, setError] = useState(null);
    const [loading, setLoading] = useState(false);
    const [planet, setPlanet] = useState("");
    const [items, setItems] = useState([]);
    const [itemsLoading, setItemsLoading] = useState(false);
    const [itemsError, setItemsError] = useState(null);
    const [search, setSearch] = useState("");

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

    const loadItems = async (targetPlanet = planet) => {
        if (!targetPlanet) return;
        setItemsLoading(true);
        setItemsError(null);
        try {
            const result = await ledgerResource.cargo(name, targetPlanet);
            setItems(result.items || []);
        } catch (err) {
            setItemsError(err?.response?.data || "Could not read the connector items.");
        } finally {
            setItemsLoading(false);
        }
    };

    useEffect(() => {
        if (!data?.planets?.length) return;
        const first = data.planets[0].planet;
        if (!planet) {
            setPlanet(first);
            return;
        }
        if (!data.planets.some(entry => entry.planet === planet)) {
            setPlanet(first);
            return;
        }
        loadItems(planet);
    }, [data, planet]);

    if (!data && !error) {
        return <Panel title="Ledger" content={<Loading label="Reading the ledger…"/>}/>;
    }
    if (error) {
        return <Panel title="Ledger" content={<p className="text-red-light">{error}</p>}/>;
    }

    const planets = data.planets || [];
    const query = search.trim().toLowerCase();
    const filteredItems = items.filter(entry =>
        !query || `${entry.item} ${entry.quality}`.toLowerCase().includes(query));
    const shortCount = filteredItems.filter(entry => entry.requested > 0 && entry.count < entry.requested).length;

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
                                    {data.schema || "n/a"} · {data.updated_at ? new Date(data.updated_at).toLocaleString() : "n/a"}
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
                title="Research levels"
                description="The highest level any planet has reached, per level-based technology. A planet behind it is raised to it; the ledger never lowers one."
                content={
                    <>
                        {(data.research || []).length === 0 &&
                            <p className="text-gray-light">No research levels recorded yet.</p>}
                        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4">
                            {(data.research || []).map(row => (
                                <div key={row.technology}
                                     className="flex items-center justify-between gap-3 border border-gray-medium p-3">
                                    <p className="min-w-0 flex-1 truncate text-dirty-white" title={row.technology}>
                                        {row.technology}
                                    </p>
                                    <p className="text-lg text-orange">L{row.level}</p>
                                </div>
                            ))}
                        </div>
                    </>
                }
            />

            <Panel
                title="Research in progress"
                description="What each planet is researching now. This is its own choice and is never written to another planet."
                content={
                    <>
                        {(data.research_planets || []).length === 0 &&
                            <p className="text-gray-light">No planet has reported its current research yet.</p>}
                        <table className="w-full text-left">
                            <thead>
                            <tr className="text-gray-light">
                                <th className="pr-4">Planet</th>
                                <th className="pr-4">Researching</th>
                            </tr>
                            </thead>
                            <tbody>
                            {(data.research_planets || []).map(row => (
                                <tr key={row.planet}>
                                    <td className="pr-4 py-1 text-dirty-white">{row.planet}</td>
                                    <td className="pr-4 py-1">{row.current || <span className="text-gray-light">idle</span>}</td>
                                </tr>
                            ))}
                            </tbody>
                        </table>
                    </>
                }
            />

            <Panel
                title="Connector cargo"
                description="The canonical ledger cargo for this connector, with the requested amount beside it. A red card means the ledger is below its request."
                actions={<Button size="sm" onClick={() => loadItems()} isLoading={itemsLoading}>Refresh items</Button>}
                content={
                    <>
                        <div className="grid gap-3 md:grid-cols-2">
                            <div>
                                <label className="label" htmlFor="ledger-planet">Planet</label>
                                <select id="ledger-planet" className="form-control" value={planet}
                                        onChange={event => setPlanet(event.target.value)}>
                                    {planets.map(row => <option key={row.planet} value={row.planet}>{row.planet}</option>)}
                                </select>
                            </div>
                            <div>
                                <label className="label" htmlFor="ledger-search">Filter</label>
                                <input id="ledger-search" className="form-control" value={search}
                                       placeholder="item or quality" onChange={event => setSearch(event.target.value)}/>
                            </div>
                        </div>
                        {itemsError && <p className="mt-3 text-red-light">{itemsError}</p>}
                        <p className="hint mt-3">
                            {filteredItems.length} item type(s) on {planet || "n/a"}
                            {shortCount > 0 ? `: ${shortCount} below request` : ": no shortages"}.
                        </p>
                        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4">
                            {filteredItems.map(row => {
                                const short = row.requested > 0 && row.count < row.requested;
                                return (
                                    <div key={`${row.item}|${row.quality}`}
                                         className={`flex items-center gap-3 border p-3 ${short ? "border-red" : "border-gray-medium"}`}
                                         style={short ? {backgroundColor: "rgba(254,90,90,0.10)"} : undefined}
                                         title={(row.requests || []).map(request => `${request.section}: ${count(request.count)}`).join(" · ")}>
                                        <ItemIcon item={row.item} className="h-10 w-10 shrink-0"/>
                                        <div className="min-w-0 flex-1">
                                            <p className="truncate text-dirty-white">{row.item}</p>
                                            <p className="text-xs text-gray-light">{row.quality || "normal"}</p>
                                            <p className={`text-sm ${short ? "text-red-light" : "text-dirty-white"}`}>
                                                {count(row.count)}
                                                {row.requested > 0 && <span className="text-gray-light"> / request {count(row.requested)}</span>}
                                            </p>
                                            {short && <p className="text-xs text-red-light">short {count(row.requested - row.count)}</p>}
                                        </div>
                                    </div>
                                );
                            })}
                        </div>
                        {!itemsLoading && filteredItems.length === 0 &&
                            <p className="mt-4 text-gray-light">No items in this ledger.</p>}
                        {itemsLoading && <p className="mt-4 text-gray-light">Reading connector items…</p>}
                    </>
                }
            />
        </>
    );
};

export default Ledger;
