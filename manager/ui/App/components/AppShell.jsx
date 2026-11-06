import React, {useState} from "react";
import {Outlet} from "react-router-dom";
import Sidebar from "./Sidebar";
import TopBar from "./TopBar";
import {Flash} from "./Flash";
import {useAuth} from "../context/AuthContext";

const AppShell = () => {
    const [menuOpen, setMenuOpen] = useState(false);
    const {user, logout} = useAuth();

    return (
        <div className="min-h-screen bg-black">
            <Sidebar open={menuOpen} onClose={() => setMenuOpen(false)}/>
            <TopBar onMenu={() => setMenuOpen(true)}
                    user={user}
                    onLogout={logout}/>
            <main className="md:ml-88 px-4 md:px-8 py-8">
                <div className="mx-auto w-full max-w-screen-2xl">
                    <Outlet/>
                </div>
                <Flash/>
            </main>
        </div>
    );
};

export default AppShell;
