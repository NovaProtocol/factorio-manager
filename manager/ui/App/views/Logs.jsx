import React, {useEffect, useState} from "react";
import Panel from "../components/Panel";
import log from "../../api/resources/log";

// Every server's log at once: two columns by three rows, one panel each.
//
// The fleet is one world, so its logs belong side by side -- when something goes wrong it
// is almost always visible in one server and not the others.
const Logs = () => {
    const [logs, setLogs] = useState({});
    const [stopped, setStopped] = useState(false);

    useEffect(() => {
        let timer = null;

        const refresh = async () => {
            try {
                setLogs(await log.all());
            } catch (error) {
                setStopped(true);
                return;
            }
            timer = setTimeout(refresh, 5000);
        };

        refresh();
        return () => timer && clearTimeout(timer);
    }, []);

    const names = Object.keys(logs).sort();

    if (stopped) {
        return <Panel title="Logs" content={<p className="text-gray-light">Not reading the logs.</p>}/>;
    }

    return (
        <div className="grid grid-cols-1 xl:grid-cols-2 gap-4">
            {names.map(name => (
                <Panel
                    key={name}
                    title={name}
                    content={
                        <pre className="text-xs overflow-y-auto h-64 whitespace-pre-wrap break-all">
                            {(logs[name] || []).join("\n") || "(nothing yet)"}
                        </pre>
                    }
                />
            ))}
            {names.length === 0 &&
                <Panel title="Logs" content={<p className="text-gray-light">Waiting for the first tail.</p>}/>}
        </div>
    );
};

export default Logs;
