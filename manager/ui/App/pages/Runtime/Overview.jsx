import React, {useEffect, useState} from "react";
import Panel from "../../components/Panel";
import DataTable from "../../components/DataTable";
import ProgressBar from "../../components/ProgressBar";
import {useFleet} from "../../context/FleetContext";
import {useProfile} from "../../context/ProfileContext";
import fleetResource from "../../../api/resources/fleet";
import nodesResource from "../../../api/resources/nodes";
import platformsResource from "../../../api/resources/platforms";

const Overview = () => {
    const fleet = useFleet();
    const {active} = useProfile();
    const [saveState, setSaveState] = useState(null);
    const [research, setResearch] = useState(null);
    const [platforms, setPlatforms] = useState([]);

    useEffect(() => {
        const poll = async () => {
            const [status, tech, platformViews] = await Promise.all([
                fleetResource.saveStatus().catch(() => null),
                nodesResource.research().catch(() => null),
                platformsResource.detail().catch(() => []),
            ]);
            setSaveState(status);
            setResearch(tech);
            setPlatforms(Array.isArray(platformViews) ? platformViews : []);
        };
        poll();
        const timer = setInterval(poll, 5000);
        return () => clearInterval(timer);
    }, []);

    const platformCount = platforms.reduce((total, view) => total + (view.platforms || []).length, 0);
    const staleViews = platforms.filter(view => view.stale).length;
    const progress = Math.round((research?.progress || 0) * 100);

    return (
        <>
            <div className="grid grid-cols-1 xl:grid-cols-3 gap-6">
                <Panel title="World" content={
                    <>
                        <p className="text-sm text-gray-light">Profile</p>
                        <p className="text-lg text-dirty-white mb-3">{active?.name || "—"}</p>
                        <p className="text-sm text-gray-light">Running</p>
                        <p className="text-lg text-dirty-white mb-3">{fleet.running.length} of {fleet.hosted.length}</p>
                        <p className="text-sm text-gray-light">Last saved</p>
                        <p className="text-dirty-white">
                            {saveState?.last_saved_at ? new Date(saveState.last_saved_at).toLocaleString() : "never"}
                        </p>
                    </>
                }/>
                <Panel title="Research" content={
                    research ? (
                        <>
                            <p className="text-lg text-dirty-white mb-2">{research.current || "Nothing being researched"}</p>
                            <ProgressBar value={progress} label="Fleet progress" detail={`${progress}%`}/>
                            <p className="hint mt-2">{research.researched?.length || 0} technologies researched across the fleet</p>
                        </>
                    ) : <p className="text-gray-light">Waiting for the first reading…</p>
                }/>
                <Panel title="Platforms" content={
                    <>
                        <p className="text-sm text-gray-light">Known platforms</p>
                        <p className="text-lg text-dirty-white mb-3">{platformCount}</p>
                        <p className="text-sm text-gray-light">Stale copies</p>
                        <p className={staleViews > 0 ? "text-orange" : "text-dirty-white"}>{staleViews}</p>
                    </>
                }/>
            </div>

            <Panel title="Planets" flush={true} content={
                <DataTable
                    columns={[
                        {key: "id", label: "Server"},
                        {key: "running", label: "Running", render: server => server.running ? "yes" : "no"},
                        {key: "players", label: "Players", align: "right", render: server => (server.players || []).length || "—"},
                        {key: "ups", label: "UPS", align: "right", render: server => server.ups == null ? "—" : Math.round(server.ups)},
                        {key: "speed", label: "Speed", align: "right", render: server => server.speed ?? "—"},
                        {key: "tick", label: "Tick", align: "right", render: server => server.tick ?? "—"},
                    ]}
                    rows={fleet.hosted}
                    rowKey={server => server.id}
                    empty="No server is running."
                />
            }/>
        </>
    );
};

export default Overview;
