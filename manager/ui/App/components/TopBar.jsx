import React, {useEffect, useRef, useState} from "react";
import {Link, useNavigate} from "react-router-dom";
import {FontAwesomeIcon} from "@fortawesome/react-fontawesome";
import {faBars, faChevronDown} from "@fortawesome/free-solid-svg-icons";
import ProfileSelect from "./ProfileSelect";
import ConfirmDialog from "./ConfirmDialog";
import {useProfile} from "../context/ProfileContext";
import {useFleet} from "../context/FleetContext";

const TopBar = ({onMenu, user, onLogout}) => {
    const [open, setOpen] = useState(false);
    const [pendingProfile, setPendingProfile] = useState(null);
    const [busy, setBusy] = useState(false);
    const menu = useRef(null);
    const navigate = useNavigate();
    const {profiles, active, activate} = useProfile();
    const fleet = useFleet();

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

    const switchTo = async name => {
        setBusy(true);
        try {
            await activate(name);
            await fleet.refresh();
            navigate(`/profile/${encodeURIComponent(name)}/status`);
            window.flash(`Now on ${name}.`, "green");
        } catch (error) {
            window.flash(error?.response?.data || "Could not switch profiles.", "red");
        } finally {
            setBusy(false);
            setPendingProfile(null);
        }
    };

    const choose = name => {
        if (fleet.anyRunning) {
            setPendingProfile(name);
        } else {
            switchTo(name);
        }
    };

    return (
        <>
            <header className="sticky top-0 z-20 flex items-center justify-between gap-3 border-b border-gray-medium bg-black px-4 py-3 md:ml-88">
                <div className="flex items-center gap-4">
                    <button className="md:hidden text-white hover:text-dirty-white" onClick={onMenu}
                            aria-label="Open menu">
                        <FontAwesomeIcon icon={faBars}/>
                    </button>
                    <ProfileSelect profiles={profiles} active={active} onSelect={choose}
                                   disabled={busy}/>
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
                                    <Link className="block px-4 py-2 text-sm hover:bg-gray-medium"
                                          to="/user-management" onClick={() => setOpen(false)}>Users</Link>
                                    <Link className="block px-4 py-2 text-sm hover:bg-gray-medium"
                                          to="/credentials" onClick={() => setOpen(false)}>Credentials</Link>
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

            <ConfirmDialog
                title="Switch profile?"
                content={<p>
                    The current world is saved and stopped first, then {pendingProfile} becomes
                    active. A failed save cancels the switch.
                </p>}
                isOpen={pendingProfile !== null}
                close={() => setPendingProfile(null)}
                onSuccess={() => switchTo(pendingProfile)}
                confirmLabel="Save and switch"
            />
        </>
    );
};

export default TopBar;
