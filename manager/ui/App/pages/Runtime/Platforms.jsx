import React, {useEffect, useState} from "react";
import Panel from "../../components/Panel";
import DataTable from "../../components/DataTable";
import EmptyState from "../../components/EmptyState";
import {Loading} from "../../components/Feedback";
import Button from "../../components/Button";
import platformsResource from "../../../api/resources/platforms";

const Platforms = () => {
    const [state, setState] = useState(null);
    const [planet, setPlanet] = useState("");
    const [error, setError] = useState(null);
    const [resyncing, setResyncing] = useState(false);
    const [note, setNote] = useState("");

    useEffect(() => {
        let timer = null;
        const load = async () => {
            try {
                const answer = await platformsResource.hub(planet || undefined);
                setState(answer);
                setError(null);
                if (!planet && answer.selected) {
                    setPlanet(answer.selected);
                }
            } catch (err) {
                setError(err?.response?.data || "Could not read the platform board.");
            } finally {
                timer = setTimeout(load, 5000);
            }
        };
        load();
        return () => timer && clearTimeout(timer);
    }, [planet]);

    const resync = async () => {
        setResyncing(true);
        setNote("");
        try {
            await platformsResource.resync();
            setNote("Requests recalculated and synced from the real platform sources.");
        } catch (err) {
            setNote(err?.response?.data || "Could not resynchronize the requests.");
        } finally {
            setResyncing(false);
        }
    };

    const columns = [
        {key: "item", label: "Item"},
        {key: "quality", label: "Quality"},
        {
            key: "group", label: "Group",
            render: row => [row.incoming && "in", row.outgoing && "out", row.buffer && "buf"].filter(Boolean).join("/") || "—",
        },
        {key: "count", label: "In hub", align: "right"},
        {key: "requested", label: "Requested", align: "right"},
    ];

    return (
        <Panel
            title="Platform hub"
            description="What each planet's connector hub holds and what its requests ask for."
            actions={<Button size="sm" isLoading={resyncing} onClick={resync}>Recalculate requests</Button>}
            content={
                <>
                    {error && <p className="mb-3 text-red-light">{error}</p>}
                    {!state && !error && <Loading/>}
                    {state && (
                        <>
                            <div className="flex flex-wrap gap-1 mb-3">
                                {(state.planets || []).map(name => (
                                    <button key={name}
                                            className={`tab ${name === state.selected ? "tab-active" : ""}`}
                                            onClick={() => setPlanet(name)}>
                                        {name}
                                    </button>
                                ))}
                            </div>
                            <p className="hint mb-3">
                                {state.totals?.items || 0} item types · {state.totals?.in_hub || 0} in hub ·{" "}
                                {state.totals?.requested || 0} requested · {state.totals?.over || 0} over the request
                            </p>
                            {note && <p className="hint mb-3">{note}</p>}
                            <DataTable columns={columns} rows={state.rows || []} rowKey={row => `${row.item}|${row.quality}`}
                                       empty="This hub has nothing in it and no requests."/>
                        </>
                    )}
                    {!state && error && <EmptyState title="No platform board" description="The space server has not reported yet."/>}
                </>
            }
        />
    );
};

export default Platforms;
