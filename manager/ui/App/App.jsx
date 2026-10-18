import React, {useCallback, useEffect, useState} from 'react';

import user from "../api/resources/user";
import fleetResource from "../api/resources/nodes";
import {getSelectedNode, setSelectedNode} from "../api/node";
import Login from "./views/Login";
import Controls from "./views/Controls";
import {BrowserRouter, Navigate, Outlet, Route, Routes} from "react-router-dom";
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
import Research from "./views/Research";
import socket from "../api/socket";

// Both guards live at module scope on purpose. Declared inside App they would be a
// new component type on every render, and React would unmount and remount the whole
// route subtree -- which refetches every page's data whenever the fleet broadcast
// arrives (it ticks every 5 seconds).
const ProtectedRoute = ({isAuthenticated}) => {
    // null is "not answered yet", and it must not be read as "not signed in": that is what
    // threw every load through the login page and back, so a single slow or failed call
    // looked exactly like being signed out.
    if (isAuthenticated === null) {
        return (
            <div className="h-screen flex items-center justify-center bg-black text-gray-light">
                Checking your session ...
            </div>
        );
    }

    if (!isAuthenticated) {
        // Where you were is kept somewhere that survives the round trip through the login
        // page. Router state does not: the page is loaded fresh, and a redirect with state
        // arrives with nothing on it.
        window.sessionStorage.setItem("where-you-were", window.location.pathname + window.location.search);
        return <Navigate to="/login" replace/>;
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

    const [isAuthenticated, setIsAuthenticated] = useState(null);
    const [currentUser, setCurrentUser] = useState(null);
    const [fleet, setFleet] = useState([]);
    const [selected, setSelected] = useState(getSelectedNode());

    const refreshFleet = useCallback(async () => {
        const list = await fleetResource.list();
        setFleet(list);

        // The few calls that still name a machine name this one. Nobody chooses it: the
        // interface is about the fleet, and a server is only somewhere to send a file.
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
            // Replaced, not added: the check below and a sign-in both land here, and two
            // handlers would put every fleet broadcast on the page twice.
            socket.off('server_status');
            socket.on('server_status', payload => {
                setFleet(JSON.parse(payload));
            });
        }
    }, [refreshFleet]);

    // The session is checked here, once, before any route decides anything.
    //
    // It used to be checked by the login page alone -- and the login page is where you were sent
    // when the check had not happened, so every load bounced through the form and back. One
    // failed call on the way was then indistinguishable from being signed out, which is what
    // "it logs me out when I refresh, for no reason" was. A refused session is still an answer;
    // anything else is retried, and only an answer sends somebody to the login page.
    useEffect(() => {
        let live = true;

        const check = async attempt => {
            try {
                const status = await user.status();
                if (!live) {
                    return;
                }

                if (status?.username) {
                    await handleAuthenticationStatus(status);
                    return;
                }
                setIsAuthenticated(false);
            } catch (error) {
                if (!live) {
                    return;
                }

                const refused = error?.response?.status === 401 || error?.response?.status === 403;
                if (!refused && attempt < 3) {
                    setTimeout(() => live && check(attempt + 1), attempt * 1000);
                    return;
                }
                setIsAuthenticated(false);
            }
        };

        check(1);
        return () => { live = false; };
    }, [handleAuthenticationStatus]);

    const handleLogout = useCallback(async () => {
        const loggedOut = await user.logout();
        if (loggedOut) {
            setIsAuthenticated(false);
            setCurrentUser(null);
        }
    }, []);

    // A page that asks about "the server" is asking about the world's state, which is all
    // six of them: any one disagreeing means the world is not running.
    const serverStatus = {
        running: fleet.length > 0 && fleet.every(server => server.running),
        selected: fleet.find(server => server.id === selected) || null
    };

    return (
        <BrowserRouter>
            <Routes>
                <Route path="login" element={<Login handleLogin={handleAuthenticationStatus}/>}/>

                {/* route with only `element` will cause the proper children to be place in `<Outlet/>` */}
                <Route element={<ProtectedRoute isAuthenticated={isAuthenticated}/>}>
                    <Route element={<Layout
                        handleLogout={handleLogout}
                        currentUser={currentUser}
                        fleet={fleet}
                    />}>
                        <Route index element={<Navigate to="/controls" replace/>}/>
                        <Route path="research" element={<Research/>}/>

                        {/* Read-only for the `user` role: mods, console, help */}
                        <Route path="mods" element={<Mods serverStatus={serverStatus} currentUser={currentUser}/>}/>
                        <Route path="console" element={<Console serverStatus={serverStatus} selected={selected}/>}/>
                        <Route path="help" element={<Help serverStatus={serverStatus}/>}/>

                        {/* Admin only */}
                        <Route element={<AdminRoute currentUser={currentUser}/>}>
                            <Route path="controls" element={<Controls
                                board={fleet}
                                isAdmin={currentUser?.role === 'admin'}
                            />}/>
                            <Route path="saves" element={<Saves isAdmin={currentUser?.role === 'admin'} board={fleet}/>}/>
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
