import React, {useState} from "react";
import {NavLink, Outlet} from "react-router-dom";
import Button from "./Button";
import {FontAwesomeIcon} from "@fortawesome/react-fontawesome";
import {faBars} from "@fortawesome/free-solid-svg-icons";
import {Flash} from "./Flash";

// The Link lives at module scope for the same reason the route guards in App do: a
// component defined inside a component is a new type on every render, so React
// remounts it instead of updating it. The sidebar re-renders whenever the fleet
// broadcast arrives, and remounting a NavLink on every tick is churn.
const Link = ({children, to, last, onNavigate}) => {
    return (
        <NavLink
            onClick={onNavigate}
            end
            to={to}
            className={({isActive}) => {
                return [
                    isActive ? "bg-orange" : "",
                    `hover:glow-orange accentuated bg-gray-light hover:bg-orange text-black font-bold py-2 px-4 w-full block${last ? '' : ' mb-1'}`,
                ].join(" ")
            }}
        >{children}</NavLink>)
}

const Layout = ({handleLogout, currentUser, fleet}) => {
    // The interface is up, so where you were has been used.
    React.useEffect(() => window.sessionStorage.removeItem("where-you-were"), []);


    const [isNavCollapsed, setIsNavCollapsed] = useState(true);

    // The `user` role is read-only: it gets the mod list, the console and the help
    // page, and nothing that changes a server.
    const isAdmin = currentUser?.role === 'admin';
    const collapseNav = () => setIsNavCollapsed(true);

    return (
        <>
            {/*Sidebar*/}
            <div className="w-full md:w-88 md:fixed md:top-0 md:left-0 bg-gray-dark md:h-screen overflow-y-auto">
                <div className="py-4 px-2 accentuated">
                    <div className="mx-4 justify-between flex text-center">
                        <span className="text-dirty-white text-xl">Factorio Fleet</span>
                        <button
                            className="md:hidden cursor-pointer text-white hover:text-dirty-white"
                            onClick={() => setIsNavCollapsed(!isNavCollapsed)}
                        >
                            <FontAwesomeIcon icon={faBars}/>
                        </button>
                    </div>
                </div>
                <div className={isNavCollapsed ? "hidden md:block" : "block"}>
                    <div className="py-4 px-2 accentuated">
                        <h1 className="text-dirty-white text-lg mb-2 mx-4">The fleet</h1>
                        <div className="text-white text-center rounded-sm bg-black shadow-inner mx-4 p-1">
                            <Link onNavigate={collapseNav} to="/research" last={true}>Research</Link>
                        </div>
                    </div>
                    <div className="py-4 px-2 accentuated">
                        <h1 className="text-dirty-white text-lg mb-2 mx-4">This server</h1>
                        <div className="text-white text-center rounded-sm bg-black shadow-inner mx-4 p-1">
                            {isAdmin && <Link onNavigate={collapseNav} to="/controls">Controls</Link>}
                            {isAdmin && <Link onNavigate={collapseNav} to="/saves">Saves</Link>}
                            <Link onNavigate={collapseNav} to="/mods">Mods</Link>
                            {isAdmin && <Link onNavigate={collapseNav} to="/server-settings">Server Settings</Link>}
                            {isAdmin && <Link onNavigate={collapseNav} to="/game-settings">Game Settings</Link>}
                            <Link onNavigate={collapseNav} to="/console" last={!isAdmin}>Console</Link>
                            {isAdmin && <Link onNavigate={collapseNav} to="/logs" last={true}>Logs</Link>}
                        </div>
                    </div>
                    <div className="py-4 px-2 accentuated">
                        <h1 className="text-dirty-white text-lg mb-2 mx-4">Game</h1>
                        <div className="text-white text-center rounded-sm bg-black shadow-inner mx-4 p-1">
                            <a href="/game" className="hover:glow-orange accentuated bg-gray-light hover:bg-orange text-black font-bold py-2 px-4 w-full block mb-1">Game overview</a>
                            <a href="/platforms" className="hover:glow-orange accentuated bg-gray-light hover:bg-orange text-black font-bold py-2 px-4 w-full block mb-1">Platforms</a>
                            <a href="/planets" className="hover:glow-orange accentuated bg-gray-light hover:bg-orange text-black font-bold py-2 px-4 w-full block">Planets</a>
                        </div>
                    </div>
                    <div className="py-4 px-2 accentuated">
                        <h1 className="text-dirty-white text-lg mb-2 mx-4">Administration</h1>
                        <div className="text-white text-center rounded-sm bg-black shadow-inner mx-4 p-1">
                            {isAdmin && <Link onNavigate={collapseNav} to="/user-management">Users</Link>}
                            {isAdmin && <Link onNavigate={collapseNav} to="/credentials">Credentials</Link>}
                            <Link onNavigate={collapseNav} to="/help" last={true}>Help</Link>
                        </div>
                    </div>
                    <div className="py-4 px-2 accentuated">
                        <div className="text-white text-center rounded-sm bg-black shadow-inner mx-4 p-1">
                            <Button type="danger" className="w-full" onClick={handleLogout}>Logout</Button>
                        </div>
                    </div>
                    <div className="accentuated-t accentuated-x md:block hidden"/>
                </div>
            </div>

            {/*Main*/}
            <div className="md:ml-88 min-h-screen">
                <div className="container mx-auto pt-16 px-6">
                    <Outlet />
                    <Flash/>
                </div>
            </div>
        </>
    );
}

export default Layout;
