import React, {useEffect, useState} from "react";
import {useParams} from "react-router-dom";
import Panel from "../../components/Panel";
import DataTable from "../../components/DataTable";
import {Loading} from "../../components/Feedback";
import profileRuntime from "../../../api/resources/profileRuntime";

const Item = ({name}) => (
    <span className="inline-flex items-center gap-2">
        <img src={profileRuntime.iconURL(name)} alt="" className="w-6 h-6"
             onError={event => { event.currentTarget.style.visibility = "hidden"; }}/>
        <span>{name}</span>
    </span>
);

const Platforms = () => {
    const {name} = useParams();
    const [list, setList] = useState(null);
    const [selected, setSelected] = useState("");
    const [detail, setDetail] = useState(null);
    const [error, setError] = useState(null);

    useEffect(() => {
        let live = true;
        profileRuntime.platforms(name)
            .then(answer => {
                if (!live) return;
                setList(answer);
                if (answer.platforms?.length) {
                    setSelected(String(answer.platforms[0].index));
                }
            })
            .catch(err => live && setError(err?.response?.data || "Could not read platforms."));
        return () => { live = false; };
    }, [name]);

    useEffect(() => {
        if (!selected) {
            setDetail(null);
            return;
        }
        let live = true;
        setDetail(null);
        profileRuntime.platform(name, selected)
            .then(answer => live && setDetail(answer))
            .catch(err => live && setError(err?.response?.data || "Could not read the platform."));
        return () => { live = false; };
    }, [name, selected]);

    if (error) {
        return <Panel title="Platforms" content={<p className="text-red-light">{error}</p>}/>;
    }
    if (!list) {
        return <Panel title="Platforms" content={<Loading/>}/>;
    }

    const aggregate = (entries, keyOf) => {
        const totals = new Map();
        for (const entry of entries || []) {
            const key = keyOf(entry);
            const current = totals.get(key);
            totals.set(key, {
                ...entry,
                count: (current?.count || 0) + (Number(entry.count ?? entry.min) || 0),
            });
        }
        return Array.from(totals.values());
    };

    const requests = aggregate((detail?.requests || []).map(entry => ({
        item: entry.item || entry.name,
        quality: entry.quality || "normal",
        count: entry.count ?? entry.min,
        from: entry.import_from || entry.request_from || "n/a",
    })), entry => `${entry.item}|${entry.quality}|${entry.from}`);
    const cargo = aggregate(detail?.cargo || [], entry => `${entry.item}|${entry.quality}`);
    const schedule = detail?.schedule || {available: false, stops: []};

    return (
        <>
            <Panel
                title="Platform"
                description="Real platforms on the space server. Read only."
                content={
                    <>
                        <label className="label" htmlFor="platform-select">Platform</label>
                        <select id="platform-select" className="form-control max-w-lg"
                                value={selected} onChange={event => setSelected(event.target.value)}>
                            {(list.platforms || []).map(platform => (
                                <option key={platform.index} value={platform.index}>
                                    {platform.name} {platform.location ? `(${platform.location})` : ""}
                                </option>
                            ))}
                        </select>
                        {detail && (
                            <p className="hint mt-3">
                                {detail.location || "in transit"} · {detail.paused ? "paused" : "active"} ·{" "}
                                {detail.bays ?? "n/a"} bays
                            </p>
                        )}
                    </>
                }
            />

            {!detail && selected && <Panel title="Platform detail" content={<Loading/>}/>}

            {detail && (
                <>
                    <Panel title="Requests" description="What this platform asks its source planets for." flush={true} content={
                        <DataTable
                            columns={[
                                {key: "item", label: "Item", render: row => <Item name={row.item}/>},
                                {key: "quality", label: "Quality"},
                                {key: "count", label: "Requested", align: "right"},
                                {key: "from", label: "From"},
                            ]}
                            rows={requests}
                            rowKey={row => `${row.item}|${row.quality}|${row.from}`}
                            empty="No requests on this platform."
                        />
                    }/>

                    <Panel title="Contents" description="Current hub inventory." flush={true} content={
                        <DataTable
                            columns={[
                                {key: "item", label: "Item", render: row => <Item name={row.item}/>},
                                {key: "quality", label: "Quality"},
                                {key: "count", label: "Amount", align: "right"},
                            ]}
                            rows={cargo}
                            rowKey={row => `${row.item}|${row.quality}`}
                            empty="This hub is empty."
                        />
                    }/>

                    <Panel title="Schedule" description="Stops and interrupts, when this Factorio build exposes them." content={
                        schedule.available ? (
                            schedule.stops?.length ? (
                                <ol className="space-y-2">
                                    {schedule.stops.map((stop, index) => (
                                        <li key={`${stop.name}-${index}`} className="text-dirty-white">
                                            {index + 1}. {stop.name}
                                        </li>
                                    ))}
                                </ol>
                            ) : <p className="hint">The schedule has no stops.</p>
                        ) : (
                            <p className="hint">{schedule.reason || "The schedule is not exposed by this build."}</p>
                        )
                    }/>
                </>
            )}
        </>
    );
};

export default Platforms;
