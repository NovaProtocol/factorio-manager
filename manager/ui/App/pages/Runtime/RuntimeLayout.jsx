import React, {useState} from "react";
import {Outlet} from "react-router-dom";
import Page from "../../components/Page";
import Panel from "../../components/Panel";
import Button from "../../components/Button";
import DataTable from "../../components/DataTable";
import StatusBadge from "../../components/StatusBadge";
import Tabs from "../../components/Tabs";
import {useFleet} from "../../context/FleetContext";
import {useAuth} from "../../context/AuthContext";
import fleetResource from "../../../api/resources/fleet";

const RuntimeLayout = () => {
    const fleet = useFleet();
    const {user} = useAuth();
    const [starting, setStarting] = useState(false);
    const isAdmin = user?.role === "admin";

    const start = async () => {
        setStarting(true);
        try {
            await fleetResource.start();
            await fleet.refresh();
        } catch (error) {
            window.flash(error?.response?.data || "The fleet did not start.", "red");
        } finally {
            setStarting(false);
        }
    };

    const tabs = [
        {label: "Overview", to: "/runtime", end: true},
        {label: "Planets", to: "/runtime/planets"},
        {label: "Platforms", to: "/runtime/platforms"},
        {label: "Research", to: "/runtime/research"},
    ];

    if (!fleet.allRunning) {
        return (
            <Page title="Runtime" description="Live state from the running world.">
                <Panel
                    title="Server not running"
                    description="Runtime is available once every hosted server is up."
                    content={
                        <>
                            <DataTable
                                columns={[
                                    {key: "id", label: "Server"},
                                    {
                                        key: "state", label: "State",
                                        render: server => <StatusBadge tone={server.running ? "running" : "stopped"}>
                                            {server.running ? "running" : "stopped"}
                                        </StatusBadge>,
                                    },
                                    {key: "address", label: "Address", render: server => server.dial_address || server.address || "—"},
                                ]}
                                rows={fleet.hosted}
                                rowKey={server => server.id}
                                empty="No server has answered yet."
                            />
                            {isAdmin && fleet.hosted.length > 0 && !fleet.anyRunning && (
                                <div className="mt-4">
                                    <Button type="success" isLoading={starting} onClick={start}>Start the fleet</Button>
                                </div>
                            )}
                        </>
                    }
                />
            </Page>
        );
    }

    return (
        <Page title="Runtime" description="The world as it is running now.">
            <Tabs items={tabs}/>
            <Outlet/>
        </Page>
    );
};

export default RuntimeLayout;
