import React from "react";
import {BrowserRouter, Navigate, Outlet, Route, Routes} from "react-router-dom";
import {AuthProvider, useAuth} from "./context/AuthContext";
import {FleetProvider} from "./context/FleetContext";
import {ProfileProvider} from "./context/ProfileContext";
import AppShell from "./components/AppShell";
import Login from "./views/Login";
import Control from "./pages/Control";
import ProfileLayout from "./pages/Profile/ProfileLayout";
import ProfileMods from "./pages/Profile/ProfileMods";
import ProfileServerSettings from "./pages/Profile/ProfileServerSettings";
import ProfileGameSettings from "./pages/Profile/ProfileGameSettings";
import Autosaves from "./pages/Profile/Autosaves";
import Advanced from "./pages/Profile/Advanced";
import Logs from "./pages/Logs";
import RuntimeLayout from "./pages/Runtime/RuntimeLayout";
import Overview from "./pages/Runtime/Overview";
import Planets from "./pages/Runtime/Planets";
import Platforms from "./pages/Runtime/Platforms";
import Research from "./pages/Runtime/Research";
import UserManagement from "./views/UserManagement/UserManagment";
import Credentials from "./views/Credentials";

const ProtectedRoute = () => {
    const {ready, authenticated} = useAuth();

    if (!ready) {
        return <div className="h-screen flex items-center justify-center bg-black text-gray-light">Checking your session…</div>;
    }
    if (!authenticated) {
        window.sessionStorage.setItem("where-you-were", window.location.pathname + window.location.search);
        return <Navigate to="/login" replace/>;
    }
    return <Outlet/>;
};

const AdminRoute = () => {
    const {user} = useAuth();
    if (user?.role !== "admin") {
        return <Navigate to="/profile/mods" replace/>;
    }
    return <Outlet/>;
};

const App = () => (
    <BrowserRouter>
        <AuthProvider>
            <FleetProvider>
                <ProfileProvider>
                    <Routes>
                        <Route path="/login" element={<Login/>}/>

                        <Route element={<ProtectedRoute/>}>
                            <Route element={<AppShell/>}>
                                <Route index element={<Navigate to="/control" replace/>}/>
                                <Route path="control" element={<Control/>}/>

                                <Route path="profile" element={<ProfileLayout/>}>
                                    <Route index element={<Navigate to="mods" replace/>}/>
                                    <Route path="mods" element={<ProfileMods/>}/>
                                    <Route path="settings" element={<ProfileServerSettings/>}/>
                                    <Route path="game-settings" element={<ProfileGameSettings/>}/>
                                    <Route path="autosaves" element={<Autosaves/>}/>
                                    <Route path="advanced" element={<Advanced/>}/>
                                </Route>

                                <Route path="logs" element={<Logs/>}/>

                                <Route path="runtime" element={<RuntimeLayout/>}>
                                    <Route index element={<Overview/>}/>
                                    <Route path="planets" element={<Planets/>}/>
                                    <Route path="platforms" element={<Platforms/>}/>
                                    <Route path="research" element={<Research/>}/>
                                </Route>

                                <Route element={<AdminRoute/>}>
                                    <Route path="user-management" element={<UserManagement/>}/>
                                    <Route path="credentials" element={<Credentials/>}/>
                                </Route>

                                <Route path="controls" element={<Navigate to="/control" replace/>}/>
                                <Route path="saves" element={<Navigate to="/profile/autosaves" replace/>}/>
                                <Route path="mods" element={<Navigate to="/profile/mods" replace/>}/>
                                <Route path="server-settings" element={<Navigate to="/profile/settings" replace/>}/>
                                <Route path="game-settings" element={<Navigate to="/profile/game-settings" replace/>}/>
                                <Route path="research" element={<Navigate to="/runtime/research" replace/>}/>
                                <Route path="game" element={<Navigate to="/runtime" replace/>}/>
                                <Route path="planets" element={<Navigate to="/runtime/planets" replace/>}/>
                                <Route path="platforms" element={<Navigate to="/runtime/platforms" replace/>}/>
                                <Route path="console" element={<Navigate to="/control" replace/>}/>
                                <Route path="help" element={<Navigate to="/control" replace/>}/>
                            </Route>
                        </Route>

                        <Route path="*" element={<Navigate to="/control" replace/>}/>
                    </Routes>
                </ProfileProvider>
            </FleetProvider>
        </AuthProvider>
    </BrowserRouter>
);

export default App;
