import React, {useEffect, useRef, useState} from "react";
import {Link} from "react-router-dom";
import {FontAwesomeIcon} from "@fortawesome/react-fontawesome";
import {faBars, faChevronDown} from "@fortawesome/free-solid-svg-icons";
import StatusBadge from "./StatusBadge";

const TopBar = ({onMenu, fleet, profile, user, onLogout}) => {
    const [open, setOpen] = useState(false);
    const menu = useRef(null);

    useEffect(() => {
        if (!open) {
            return;
        }
        const close = event => {
            if (menu.current && !menu.current.contains(event.target)) {
                setOpen(false);
            }
        };
        document.addEventListener("mousedown", close);
        return () => document.removeEventListener("mousedown", close);
    }, [open]);

    const running = fleet?.allRunning;
    const partially = fleet?.partiallyRunning;
    const tone = running ? "running" : partially ? "warning" : "stopped";
    const label = running ? "Fleet running" : partially ? "Partly running" : "Fleet stopped";

    return (
        <header className="sticky top-0 z-20 flex items-center justify-between gap-3 border-b border-gray-medium bg-black px-4 py-3 md:ml-88">
            <div className="flex items-center gap-3">
                <button className="md:hidden text-white hover:text-dirty-white" onClick={onMenu} aria-label="Open menu">
                    <FontAwesomeIcon icon={faBars}/>
                </button>
                <StatusBadge tone={tone}>{label}</StatusBadge>
                {profile && (
                    <Link to="/profile" className="text-sm text-gray-light hover:text-orange">
                        Profile: <span className="text-dirty-white">{profile.name}</span>
                    </Link>
                )}
            </div>

            <div className="relative" ref={menu}>
                <button className="flex items-center gap-2 text-sm text-gray-light hover:text-orange"
                        onClick={() => setOpen(value => !value)}>
                    {user?.username || "Account"}
                    <FontAwesomeIcon icon={faChevronDown}/>
                </button>
                {open && (
                    <div className="absolute right-0 mt-2 w-48 bg-gray-dark shadow-xl accentuated py-1">
                        {user?.role === "admin" && (
                            <>
                                <Link className="block px-4 py-2 text-sm hover:bg-gray-medium" to="/user-management" onClick={() => setOpen(false)}>Users</Link>
                                <Link className="block px-4 py-2 text-sm hover:bg-gray-medium" to="/credentials" onClick={() => setOpen(false)}>Credentials</Link>
                            </>
                        )}
                        <button className="block w-full text-left px-4 py-2 text-sm text-red-light hover:bg-gray-medium"
                                onClick={() => { setOpen(false); onLogout(); }}>
                            Logout
                        </button>
                    </div>
                )}
            </div>
        </header>
    );
};

export default TopBar;
