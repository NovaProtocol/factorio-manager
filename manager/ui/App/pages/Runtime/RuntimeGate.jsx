import React, {useEffect, useState} from "react";
import {Link, Navigate} from "react-router-dom";
import Page from "../../components/Page";
import Panel from "../../components/Panel";
import StatusBadge, {toneFor} from "../../components/StatusBadge";
import {Loading} from "../../components/Feedback";
import {useProfile} from "../../context/ProfileContext";
import controlResource from "../../../api/resources/control";

const RuntimeGate = () => {
    const {active} = useProfile();
    const [status, setStatus] = useState(null);

    useEffect(() => {
        let live = true;
        controlResource.status().then(value => live && setStatus(value)).catch(() => live && setStatus(null));
        return () => { live = false; };
    }, []);

    if (!status) {
        return <Page title="Runtime" description="Live state from the running world."><Panel title="Runtime" content={<Loading/>}/></Page>;
    }

    const running = (status.servers || []).length > 0 && (status.servers || []).every(server => server.running);
    if (running && active) {
        return <Navigate to={`/profile/${active.name}/runtime/research`} replace/>;
    }

    return (
        <Page title="Runtime" description="Live state from the running world.">
            <Panel
                title="Server not running"
                content={
                    <>
                        <div className="flex flex-wrap items-center gap-3">
                            <StatusBadge tone={toneFor(status.state)}>{status.label}</StatusBadge>
                            <p className="text-gray-light">{status.detail}</p>
                        </div>
                        <p className="mt-4">
                            Start the fleet from <Link className="text-orange" to="/control">Control</Link> to see
                            research, planets, platforms and players.
                        </p>
                    </>
                }
            />
        </Page>
    );
};

export default RuntimeGate;
