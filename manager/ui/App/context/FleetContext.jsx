import React, {createContext, useCallback, useContext, useEffect, useMemo, useState} from "react";
import nodesResource from "../../api/resources/nodes";
import socket from "../../api/socket";

const FleetContext = createContext(null);

export const FleetProvider = ({children}) => {
    const [servers, setServers] = useState([]);

    const refresh = useCallback(async () => {
        const list = await nodesResource.list();
        setServers(Array.isArray(list) ? list : []);
        return list;
    }, []);

    useEffect(() => {
        refresh().catch(() => {});
        socket.emit("server status subscribe");

        const onStatus = payload => {
            try {
                const list = JSON.parse(payload);
                if (Array.isArray(list)) {
                    setServers(list);
                }
            } catch (error) {
                // A malformed broadcast is ignored; the poll below still refreshes.
                void error;
            }
        };

        socket.on("server_status", onStatus);
        const timer = setInterval(() => refresh().catch(() => {}), 5000);

        return () => {
            socket.off("server_status", onStatus);
            clearInterval(timer);
        };
    }, [refresh]);

    const value = useMemo(() => {
        const hosted = servers.filter(server => !server.external);
        const running = hosted.filter(server => server.running);
        return {
            servers,
            hosted,
            running,
            anyRunning: running.length > 0,
            allRunning: hosted.length > 0 && running.length === hosted.length,
            partiallyRunning: running.length > 0 && running.length < hosted.length,
            refresh,
        };
    }, [servers, refresh]);

    return <FleetContext.Provider value={value}>{children}</FleetContext.Provider>;
};

export const useFleet = () => useContext(FleetContext);
