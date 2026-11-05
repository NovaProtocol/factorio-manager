import React, {useEffect, useRef, useState} from "react";
import {FontAwesomeIcon} from "@fortawesome/react-fontawesome";
import {faChevronDown} from "@fortawesome/free-solid-svg-icons";

// One place to choose the world. The selected profile is the only one Control may start.
const ProfileSelect = ({profiles, active, onSelect, disabled = false}) => {
    const [open, setOpen] = useState(false);
    const root = useRef(null);

    useEffect(() => {
        if (!open) {
            return;
        }
        const close = event => {
            if (root.current && !root.current.contains(event.target)) {
                setOpen(false);
            }
        };
        const escape = event => event.key === "Escape" && setOpen(false);
        document.addEventListener("mousedown", close);
        document.addEventListener("keydown", escape);
        return () => {
            document.removeEventListener("mousedown", close);
            document.removeEventListener("keydown", escape);
        };
    }, [open]);

    const choose = name => {
        setOpen(false);
        if (name !== active?.name) {
            onSelect(name);
        }
    };

    return (
        <div className="relative" ref={root}>
            <button type="button"
                    className="flex items-center gap-2 text-sm text-gray-light hover:text-orange"
                    aria-haspopup="listbox"
                    aria-expanded={open}
                    disabled={disabled}
                    onClick={() => setOpen(value => !value)}>
                <span className="text-gray-light">Profile:</span>
                <span className={active ? "text-dirty-white" : "text-orange"}>
                    {active?.name || "No profile selected"}
                </span>
                <FontAwesomeIcon icon={faChevronDown}/>
            </button>
            {open && (
                <div className="absolute left-0 mt-2 w-64 bg-gray-dark shadow-xl accentuated py-1 z-30"
                     role="listbox">
                    {profiles.length === 0 && (
                        <p className="px-4 py-2 text-sm text-gray-light">No profiles yet.</p>
                    )}
                    {profiles.map(profile => (
                        <button key={profile.name}
                                type="button"
                                role="option"
                                aria-selected={profile.name === active?.name}
                                className="block w-full text-left px-4 py-2 text-sm hover:bg-gray-medium"
                                onClick={() => choose(profile.name)}>
                            <span className={profile.name === active?.name ? "text-orange" : "text-dirty-white"}>
                                {profile.name}
                            </span>
                            <span className="ml-2 text-xs text-gray-light">
                                {profile.active ? "active" : `${profile.mods} mods`}
                            </span>
                        </button>
                    ))}
                </div>
            )}
        </div>
    );
};

export default ProfileSelect;
