import React, {useEffect, useMemo, useRef, useState} from "react";
import Page from "../components/Page";
import Panel from "../components/Panel";
import Button from "../components/Button";
import EmptyState from "../components/EmptyState";
import logsResource from "../../api/resources/logs";

const Logs = () => {
    const [data, setData] = useState({manager: [], servers: {}});
    const [ledgerLines, setLedgerLines] = useState([]);
    const [selected, setSelected] = useState("manager");
    const [filter, setFilter] = useState("");
    const [wrap, setWrap] = useState(false);
    const [paused, setPaused] = useState(false);
    const [error, setError] = useState(null);
    const pane = useRef(null);

    useEffect(() => {
        let timer = null;
        const refresh = async () => {
            try {
                setData(await logsResource.all());
                setError(null);
            } catch (err) {
                setError(err?.response?.data || "Could not read the logs.");
            }
            // Separate call, separate failure: the ledger log must open even when the fleet is
            // down or a node refuses, which is exactly when it is wanted.
            try {
                const ledger = await logsResource.ledger();
                setLedgerLines(ledger.lines || []);
            } catch (err) {
                // A manager restart, or a dropped request, must not throw away the lines that
                // are already on screen: the log is kept and only a first read that never
                // succeeded is reported as a failure.
                if (ledgerLines.length === 0) {
                    setLedgerLines(["Could not read the ledger log yet (" +
                        (err?.response?.data || err.message) + "); retrying."]);
                }
            } finally {
                if (!paused) {
                    timer = setTimeout(refresh, 3000);
                }
            }
        };
        refresh();
        return () => timer && clearTimeout(timer);
    }, [paused]);

    const sources = useMemo(() => {
        const list = [
            {key: "ledger", label: "Ledger", lines: ledgerLines || []},
            {key: "manager", label: "Manager", lines: data.manager || []},
        ];
        Object.entries(data.servers || {}).sort(([a], [b]) => a.localeCompare(b))
            .forEach(([name, lines]) => list.push({key: name, label: name, lines: lines || []}));
        return list;
    }, [data, ledgerLines]);

    const current = sources.find(source => source.key === selected) || sources[0];

    const lines = useMemo(() => {
        if (!current) {
            return [];
        }
        if (!filter.trim()) {
            return current.lines;
        }
        const needle = filter.toLowerCase();
        return current.lines.filter(line => line.toLowerCase().includes(needle));
    }, [current, filter]);

    useEffect(() => {
        const node = pane.current;
        if (!node) {
            return;
        }
        const nearBottom = node.scrollHeight - node.scrollTop - node.clientHeight < 80;
        if (nearBottom) {
            node.scrollTop = node.scrollHeight;
        }
    }, [lines]);

    return (
        <Page title="Logs" description="The ledger, the manager and every server, side by side in one reading pane.">
            {error && <p className="text-red-light">{error}</p>}

            <div className="grid grid-cols-1 lg:grid-cols-[16rem_1fr] gap-4 min-w-0">
                <Panel title="Sources" className="min-w-0" flush={true} content={
                    <>
                        <div className="lg:hidden p-3">
                            <select className="form-control" value={selected} onChange={event => setSelected(event.target.value)}>
                                {sources.map(source => <option key={source.key} value={source.key}>{source.label}</option>)}
                            </select>
                        </div>
                        <div className="hidden lg:block py-2">
                            {sources.map(source => (
                                <button key={source.key}
                                        className={`block w-full px-4 py-2 text-left text-sm ${source.key === selected ? "bg-orange text-black font-bold" : "hover:bg-gray-medium"}`}
                                        onClick={() => setSelected(source.key)}>
                                    <span className="flex justify-between gap-2">
                                        <span>{source.label}</span>
                                        <span className={source.key === selected ? "text-black" : "text-gray-light"}>{source.lines.length}</span>
                                    </span>
                                </button>
                            ))}
                        </div>
                    </>
                }/>

                <Panel
                    className="min-w-0"
                    title={current ? current.label : "No source"}
                    actions={
                        <div className="flex flex-wrap items-center gap-2">
                            <input className="form-control w-48" placeholder="Filter lines"
                                   value={filter} onChange={event => setFilter(event.target.value)}/>
                            <Button size="sm" onClick={() => setWrap(value => !value)}>{wrap ? "No wrap" : "Wrap"}</Button>
                            <Button size="sm" onClick={() => setPaused(value => !value)}>
                                {paused ? "Resume" : "Pause"}
                            </Button>
                        </div>
                    }
                    flush={true}
                    content={lines.length > 0
                        ? <pre ref={pane}
                               className={`m-0 h-[65vh] w-full overflow-auto bg-black p-4 text-xs leading-5 ${wrap ? "whitespace-pre-wrap break-all" : "whitespace-pre"}`}>
                            {lines.join("\n")}
                        </pre>
                        : <EmptyState title="No lines yet" description="The source has not produced output, or the filter matches nothing."/>}
                />
            </div>
        </Page>
    );
};

export default Logs;
