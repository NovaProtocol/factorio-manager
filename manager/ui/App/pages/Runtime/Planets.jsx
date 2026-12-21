import React, {useEffect, useState} from "react";
import {useParams} from "react-router-dom";
import Panel from "../../components/Panel";
import DataTable from "../../components/DataTable";
import StatusBadge, {toneFor} from "../../components/StatusBadge";
import {Loading} from "../../components/Feedback";
import profileRuntime from "../../../api/resources/profileRuntime";

const Planets = () => {
    const {name} = useParams();
    const [state, setState] = useState(null);
    const [error, setError] = useState(null);

    useEffect(() => {
        let timer = null;
        const load = async () => {
            try {
                setState(await profileRuntime.planets(name));
                setError(null);
            } catch (err) {
                setError(err?.response?.data || "Could not read the planet state.");
            } finally {
                timer = setTimeout(load, 5000);
            }
        };
        load();
        return () => timer && clearTimeout(timer);
    }, [name]);

    if (error) {
        return <Panel title="Planets" content={<p className="text-red-light">{error}</p>}/>;
    }
    if (!state) {
        return <Panel title="Planets" content={<Loading/>}/>;
    }

    return (
        <Panel title="Planets" description="Live in-game state from each server. Read only." flush={true} content={
            <DataTable
                columns={[
                    {key: "name", label: "Server", render: server => server.name || server.id},
                    {
                        key: "state", label: "State", render: server => (
                            <StatusBadge tone={toneFor(server.state)}>{server.state}</StatusBadge>
                        ),
                    },
                    {
                        key: "ups", label: "UPS", align: "right",
                        render: server => server.ups == null ? "n/a" : Math.round(server.ups),
                    },
                    {key: "speed", label: "Speed", align: "right", render: server => server.speed ?? "n/a"},
                    {key: "tick", label: "Tick", align: "right", render: server => server.tick ?? "n/a"},
                    {key: "paused", label: "Paused", render: server => server.paused ? "yes" : "no"},
                    {
                        key: "players", label: "Players",
                        render: server => (server.players || []).length ? server.players.join(", ") : "n/a",
                    },
                    {
                        key: "ram_mib", label: "RAM", align: "right",
                        render: server => server.ram_mib ? `${Math.round(server.ram_mib)} MiB` : "n/a",
                    },
                ]}
                rows={state.servers || []}
                rowKey={server => server.id}
                empty="No server is running."
            />
        }/>
    );
};

export default Planets;
