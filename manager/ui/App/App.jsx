import React from "react";
import {BrowserRouter, Navigate, Outlet, Route, Routes, useParams} from "react-router-dom";
import {AuthProvider, useAuth} from "./context/AuthContext";
import {FleetProvider} from "./context/FleetContext";
import {ProfileProvider, useProfile} from "./context/ProfileContext";
import AppShell from "./components/AppShell";
import Login from "./views/Login";
import Control from "./pages/Control";
import ProfileHome from "./pages/Profile/ProfileHome";
import ProfileLayout from "./pages/Profile/ProfileLayout";
import ProfileStatus from "./pages/Profile/ProfileStatus";
import ProfileMods from "./pages/Profile/ProfileMods";
import ProfileServerSettings from "./pages/Profile/ProfileServerSettings";
import ProfileGameSettings from "./pages/Profile/ProfileGameSettings";
import Autosaves from "./pages/Profile/Autosaves";
import Ledger from "./pages/Profile/Ledger";
import Advanced from "./pages/Profile/Advanced";
import Debug from "./pages/Profile/Debug";
import Logs from "./pages/Logs";
import RuntimeGate from "./pages/Runtime/RuntimeGate";
import RuntimeLayout from "./pages/Runtime/RuntimeLayout";
import Planets from "./pages/Runtime/Planets";
import Platforms from "./pages/Runtime/Platforms";
import Research from "./pages/Runtime/Research";
import Players from "./pages/Runtime/Players";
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
        return <Navigate to="/profile" replace/>;
    }
    return <Outlet/>;
};

const LegacyProfileRedirect = ({tab}) => {
    const {active} = useProfile();
    return <Navigate to={active ? `/profile/${active.name}/${tab}` : "/profile"} replace/>;
};

const LegacyProfileIndex = () => {
    const {name} = useParams();
    return <Navigate to={`/profile/${name}/status`} replace/>;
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

                            <Route path="profile" element={<ProfileHome/>}/>
                            <Route path="profile/:name" element={<ProfileLayout/>}>
                                <Route index element={<LegacyProfileIndex/>}/>
                                <Route path="status" element={<ProfileStatus/>}/>
                                <Route path="mods" element={<ProfileMods/>}/>
                                <Route path="settings" element={<ProfileServerSettings/>}/>
                                <Route path="game-settings" element={<ProfileGameSettings/>}/>
                                <Route path="autosaves" element={<Autosaves/>}/>
                                <Route path="ledger" element={<Ledger/>}/>
                                <Route path="advanced" element={<Advanced/>}/>
                                <Route path="debug" element={<Debug/>}/>
                                <Route path="runtime" element={<RuntimeLayout/>}>
                                    <Route index element={<Navigate to="research" replace/>}/>
                                    <Route path="research" element={<Research/>}/>
                                    <Route path="planets" element={<Planets/>}/>
                                    <Route path="platforms" element={<Platforms/>}/>
                                    <Route path="players" element={<Players/>}/>
                                </Route>
                            </Route>

                            <Route path="profile/mods" element={<LegacyProfileRedirect tab="mods"/>}/>
                            <Route path="profile/settings" element={<LegacyProfileRedirect tab="settings"/>}/>
                            <Route path="profile/game-settings" element={<LegacyProfileRedirect tab="game-settings"/>}/>
                            <Route path="profile/autosaves" element={<LegacyProfileRedirect tab="autosaves"/>}/>
                            <Route path="profile/advanced" element={<LegacyProfileRedirect tab="advanced"/>}/>

                            <Route path="logs" element={<Logs/>}/>
                            <Route path="runtime" element={<RuntimeGate/>}/>
                            <Route path="runtime/research" element={<Navigate to="/runtime" replace/>}/>
                            <Route path="runtime/planets" element={<Navigate to="/runtime" replace/>}/>
                            <Route path="runtime/platforms" element={<Navigate to="/runtime" replace/>}/>
                            <Route path="runtime/players" element={<Navigate to="/runtime" replace/>}/>

                            <Route element={<AdminRoute/>}>
                                <Route path="user-management" element={<UserManagement/>}/>
                                <Route path="credentials" element={<Credentials/>}/>
                            </Route>

                            <Route path="controls" element={<Navigate to="/control" replace/>}/>
                            <Route path="saves" element={<Navigate to="/runtime" replace/>}/>
                            <Route path="mods" element={<Navigate to="/runtime" replace/>}/>
                            <Route path="server-settings" element={<Navigate to="/runtime" replace/>}/>
                            <Route path="game-settings" element={<Navigate to="/runtime" replace/>}/>
                            <Route path="research" element={<Navigate to="/runtime" replace/>}/>
                            <Route path="game" element={<Navigate to="/runtime" replace/>}/>
                            <Route path="planets" element={<Navigate to="/runtime" replace/>}/>
                            <Route path="platforms" element={<Navigate to="/runtime" replace/>}/>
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
