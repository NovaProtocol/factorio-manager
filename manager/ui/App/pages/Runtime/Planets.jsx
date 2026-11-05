import React from "react";
import Panel from "../../components/Panel";
import DataTable from "../../components/DataTable";
import {useFleet} from "../../context/FleetContext";

const Planets = () => {
    const fleet = useFleet();

    return (
        <Panel title="The servers" flush={true} content={
            <DataTable
                columns={[
                    {key: "id", label: "Server"},
                    {key: "running", label: "Running", render: server => server.running ? "yes" : "no"},
                    {key: "ups", label: "UPS", align: "right", render: server => server.ups == null ? "—" : Math.round(server.ups)},
                    {key: "speed", label: "Speed", align: "right", render: server => server.speed ?? "—"},
                    {key: "players", label: "Players", align: "right", render: server => (server.players || []).length || "—"},
                    {key: "tick", label: "Tick", align: "right", render: server => server.tick ?? "—"},
                    {key: "address", label: "Address", render: server => server.dial_address || server.address || "—"},
                ]}
                rows={fleet.hosted}
                rowKey={server => server.id}
                empty="No server has answered yet."
            />
        }/>
    );
};

export default Planets;
