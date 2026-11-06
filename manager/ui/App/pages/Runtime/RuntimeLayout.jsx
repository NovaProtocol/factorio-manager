import React, {useEffect, useState} from "react";
import {Outlet, useParams} from "react-router-dom";
import Panel from "../../components/Panel";
import StatusBadge, {toneFor} from "../../components/StatusBadge";
import Tabs from "../../components/Tabs";
import {Loading} from "../../components/Feedback";
import {useProfile} from "../../context/ProfileContext";
import controlResource from "../../../api/resources/control";

const RuntimeLayout = () => {
    const {name} = useParams();
    const {active} = useProfile();
    const [status, setStatus] = useState(null);

    useEffect(() => {
        let timer = null;
        const load = () => {
            controlResource.status()
                .then(value => setStatus(value))
                .catch(() => setStatus(null))
                .finally(() => { timer = setTimeout(load, 5000); });
        };
        load();
        return () => timer && clearTimeout(timer);
    }, []);

    if (active?.type === "single") {
        return (
            <Panel title="Runtime unavailable" content={
                <p className="text-gray-light">
                    This is a Single Server profile. Runtime pages exist only for Multi Server profiles.
                </p>
            }/>
        );
    }

    if (!status) {
        return <Panel title="Runtime" content={<Loading/>}/>;
    }

    const running = (status.servers || []).length > 0 && (status.servers || []).every(server => server.running);
    if (!running) {
        return (
            <Panel
                title="Server not running"
                content={
                    <>
                        <div className="flex items-center gap-3">
                            <StatusBadge tone={toneFor(status.state)}>{status.label}</StatusBadge>
                            <p className="text-gray-light">{status.detail}</p>
                        </div>
                        <p className="mt-3 hint">Start the server from Control first.</p>
                    </>
                }
            />
        );
    }

    const tabs = [
        {label: "Research", to: `/profile/${name}/runtime/research`},
        {label: "Planets", to: `/profile/${name}/runtime/planets`},
        {label: "Platforms", to: `/profile/${name}/runtime/platforms`},
        {label: "Players", to: `/profile/${name}/runtime/players`},
    ];

    return (
        <>
            <Tabs items={tabs}/>
            <Outlet/>
        </>
    );
};

export default RuntimeLayout;
