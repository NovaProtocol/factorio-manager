import React, {useCallback, useEffect, useState} from 'react';

import user from "../api/resources/user";
import fleetResource from "../api/resources/nodes";
import {getSelectedNode, setSelectedNode} from "../api/node";
import Login from "./views/Login";
import {Navigate, Route, Routes} from "react-router";
import Controls from "./views/Controls";
import {BrowserRouter, Outlet} from "react-router-dom";
import Logs from "./views/Logs";
import Saves from "./views/Saves/Saves";
import Layout from "./components/Layout";
import Mods from "./views/Mods/Mods";
import UserManagement from "./views/UserManagement/UserManagment";
import ServerSettings from "./views/ServerSettings";
import GameSettings from "./views/GameSettings";
import Console from "./views/Console";
import Help from "./views/Help";
import Credentials from "./views/Credentials";
import Servers from "./views/Servers";
import Research from "./views/Research";
import socket from "../api/socket";

// Both guards live at module scope on purpose. Declared inside App they would be a
// new component type on every render, and React would unmount and remount the whole
// route subtree -- which refetches every page's data whenever the fleet broadcast
// arrives (it ticks every 5 seconds).
const ProtectedRoute = ({isAuthenticated}) => {
    if (!isAuthenticated) {
        return <Navigate to="/login" state={{from: window.location.pathname}}/>;
    }
    return <Outlet/>;
}

// Everything under this route is admin-only. A user-role account is sent to the mod
// list, the widest page it may see, rather than shown a dead link.
const AdminRoute = ({currentUser}) => {
    if (currentUser?.role !== 'admin') {
        return <Navigate to="/mods" replace/>;
    }
    return <Outlet/>;
}

const App = () => {

    const [isAuthenticated, setIsAuthenticated] = useState(false);
    const [currentUser, setCurrentUser] = useState(null);
    const [fleet, setFleet] = useState([]);
    const [selected, setSelected] = useState(getSelectedNode());

    const refreshFleet = useCallback(async () => {
        const list = await fleetResource.list();
        setFleet(list);

        // First run, and any run whose remembered server has been renamed out of the
        // topology: pick one rather than leaving every page without a server.
        const remembered = getSelectedNode();
        if (!list.some(server => server.id === remembered) && list.length) {
            setSelectedNode(list[0].id);
            setSelected(list[0].id);
        }

        return list;
    }, []);

    const handleAuthenticationStatus = useCallback(async current => {
        if (current?.username) {
            setCurrentUser(current);
            setIsAuthenticated(true);

            await refreshFleet();

            socket.emit('server status subscribe');
            socket.on('server_status', payload => {
                setFleet(JSON.parse(payload));
            });
        }
    }, [refreshFleet]);

    const handleLogout = useCallback(async () => {
        const loggedOut = await user.logout();
        if (loggedOut) {
            setIsAuthenticated(false);
            setCurrentUser(null);
        }
    }, []);

    const handleSelect = useCallback(id => {
        setSelectedNode(id);
        setSelected(id);
    }, []);

    // Every page that asks for a server's status is really asking about the server
    // the sidebar chose, so it is decided once here and passed down.
    const serverStatus = fleet.find(server => server.id === selected) || null;

    return (
        <BrowserRouter>
            <Routes>
                <Route path="login" element={<Login handleLogin={handleAuthenticationStatus}/>}/>

                {/* route with only `element` will cause the proper children to be place in `<Outlet/>` */}
                <Route element={<ProtectedRoute isAuthenticated={isAuthenticated}/>}>
                    {/* Keyed on the server, so choosing another one remounts the pages
                        below and they load its data rather than keeping the old. */}
                    <Route element={<Layout
                        key={selected}
                        handleLogout={handleLogout}
                        currentUser={currentUser}
                        fleet={fleet}
                        selected={selected}
                        onSelect={handleSelect}
                    />}>
                        <Route index element={<Navigate to="/servers" replace/>}/>
                        <Route path="servers" element={<Servers
                            fleet={fleet}
                            selected={selected}
                            onSelect={handleSelect}
                            isAdmin={currentUser?.role === 'admin'}
                        />}/>
                        <Route path="research" element={<Research/>}/>

                        {/* Read-only for the `user` role: mods, console, help */}
                        <Route path="mods" element={<Mods serverStatus={serverStatus} currentUser={currentUser}/>}/>
                        <Route path="console" element={<Console serverStatus={serverStatus} selected={selected}/>}/>
                        <Route path="help" element={<Help serverStatus={serverStatus}/>}/>

                        {/* Admin only */}
                        <Route element={<AdminRoute currentUser={currentUser}/>}>
                            <Route path="controls" element={<Controls serverStatus={serverStatus}/>}/>
                            <Route path="saves" element={<Saves serverStatus={serverStatus}/>}/>
                            <Route path="server-settings" element={<ServerSettings serverStatus={serverStatus}/>}/>
                            <Route path="game-settings" element={<GameSettings serverStatus={serverStatus}/>}/>
                            <Route path="logs" element={<Logs serverStatus={serverStatus}/>}/>
                            <Route path="user-management" element={<UserManagement serverStatus={serverStatus}/>}/>
                            <Route path="credentials" element={<Credentials serverStatus={serverStatus}/>}/>
                        </Route>
                    </Route>
                </Route>
            </Routes>
        </BrowserRouter>
    );
}

export default App;
