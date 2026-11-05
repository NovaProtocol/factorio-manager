import React, {useEffect, useState} from "react";
import {useParams} from "react-router-dom";
import Panel from "../../components/Panel";
import StatusBadge from "../../components/StatusBadge";
import {Loading} from "../../components/Feedback";
import profileRuntime from "../../../api/resources/profileRuntime";

const aggregate = entries => {
    const totals = new Map();
    for (const entry of entries || []) {
        const key = `${entry.item}|${entry.quality}`;
        const current = totals.get(key);
        totals.set(key, {
            ...entry,
            count: (current?.count || 0) + (Number(entry.count) || 0),
        });
    }
    return Array.from(totals.values());
};

const Item = ({name, count}) => (
    <span className="inline-flex items-center gap-2 bg-gray-dark px-2 py-1 mr-1 mb-1">
        <img src={profileRuntime.iconURL(name)} alt="" className="w-5 h-5"
             onError={event => { event.currentTarget.style.visibility = "hidden"; }}/>
        <span>{name}</span>
        <span className="text-gray-light">×{count}</span>
    </span>
);

const Players = () => {
    const {name} = useParams();
    const [state, setState] = useState(null);
    const [error, setError] = useState(null);

    useEffect(() => {
        let timer = null;
        const load = async () => {
            try {
                setState(await profileRuntime.players(name));
                setError(null);
            } catch (err) {
                setError(err?.response?.data || "Could not read players.");
            } finally {
                timer = setTimeout(load, 5000);
            }
        };
        load();
        return () => timer && clearTimeout(timer);
    }, [name]);

    if (error) {
        return <Panel title="Players" content={<p className="text-red-light">{error}</p>}/>;
    }
    if (!state) {
        return <Panel title="Players" content={<Loading/>}/>;
    }

    return (
        <Panel title="Players" description="Connected players and their current inventory. Read only." content={
            state.count === 0 ? <p className="hint">No players connected.</p> : (
                <div className="space-y-4">
                    {state.players.map(player => (
                        <div key={`${player.server}-${player.name}`} className="border border-gray-medium p-4">
                            <div className="flex flex-wrap items-center gap-3">
                                <span className="text-lg text-dirty-white">{player.name}</span>
                                <StatusBadge tone={player.online ? "working" : "stopped"}>
                                    {player.online ? "online" : "offline"}
                                </StatusBadge>
                                <span className="hint">
                                    {player.server} · {player.surface || "unknown surface"}
                                    {player.has_body ? " · body here" : " · remote view"}
                                </span>
                            </div>
                            {player.error && <p className="text-red-light mt-2">{player.error}</p>}
                            <p className="text-sm text-gray-light mt-3">Inventory</p>
                            <div className="mt-1">
                                {(player.inventory || []).length
                                    ? aggregate(player.inventory).map(item => (
                                        <Item key={`${item.item}-${item.quality}`}
                                              name={item.item} count={item.count}/>
                                    ))
                                    : <span className="hint">Empty.</span>}
                            </div>
                            {(player.armor || []).length > 0 && (
                                <>
                                    <p className="text-sm text-gray-light mt-3">Armor</p>
                                    <div className="mt-1">
                                        {player.armor.map(item => (
                                            <Item key={`${item.item}-${item.quality}`}
                                                  name={item.item} count={item.count}/>
                                        ))}
                                    </div>
                                </>
                            )}
                        </div>
                    ))}
                </div>
            )
        }/>
    );
};

export default Players;
