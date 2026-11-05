import React, {useState} from "react";
import {Outlet} from "react-router-dom";
import Sidebar from "./Sidebar";
import TopBar from "./TopBar";
import {Flash} from "./Flash";
import {useAuth} from "../context/AuthContext";
import {useFleet} from "../context/FleetContext";
import {useProfile} from "../context/ProfileContext";

const AppShell = () => {
    const [menuOpen, setMenuOpen] = useState(false);
    const {user, logout} = useAuth();
    const fleet = useFleet();
    const {active} = useProfile();

    return (
        <div className="min-h-screen bg-black">
            <Sidebar open={menuOpen} onClose={() => setMenuOpen(false)}/>
            <TopBar onMenu={() => setMenuOpen(true)}
                    fleet={fleet}
                    profile={active}
                    user={user}
                    onLogout={logout}/>
            <main className="md:ml-88 px-4 md:px-8 py-8">
                <div className="mx-auto w-full max-w-6xl">
                    <Outlet/>
                </div>
                <Flash/>
            </main>
        </div>
    );
};

export default AppShell;
