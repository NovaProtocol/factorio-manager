import React from "react";
import {NavLink} from "react-router-dom";
import {FontAwesomeIcon} from "@fortawesome/react-fontawesome";
import {faXmark} from "@fortawesome/free-solid-svg-icons";
import {NAVIGATION} from "../navigation";
import {useProfile} from "../context/ProfileContext";

const itemClass = ({isActive}) => [
    "accentuated block w-full py-2 px-4 font-bold text-black",
    isActive ? "bg-orange" : "bg-gray-light hover:bg-orange hover:glow-orange",
].join(" ");

const NavItem = ({item, onNavigate, nested = false}) => (
    <NavLink to={item.to} end={item.end} onClick={onNavigate}
             className={itemClass}
             style={nested ? {paddingLeft: "1.75rem"} : undefined}>
        {item.label}
    </NavLink>
);

const Sidebar = ({open, onClose}) => {
    const {active} = useProfile();
    const navigation = active?.type === "single"
        ? NAVIGATION.filter(item => item.to !== "/runtime")
        : NAVIGATION;

    return (
    <>
        {open && <div className="fixed inset-0 z-30 bg-black bg-opacity-60 md:hidden" onClick={onClose}/>}
        <aside className={`fixed top-0 left-0 z-40 h-screen w-88 overflow-y-auto bg-gray-dark transition-transform md:translate-x-0 ${open ? "translate-x-0" : "-translate-x-full"}`}>
            <div className="px-2 py-4 accentuated flex items-center justify-between">
                <span className="mx-4 text-xl text-dirty-white">Factorio Fleet</span>
                <button className="md:hidden mr-2 text-white hover:text-dirty-white" onClick={onClose} aria-label="Close menu">
                    <FontAwesomeIcon icon={faXmark}/>
                </button>
            </div>
            <nav className="px-2 py-4 space-y-1">
                {navigation.map(item => (
                    <div key={item.to}>
                        {item.children
                            ? <div className="px-4 py-2 text-lg font-bold text-dirty-white">{item.label}</div>
                            : <NavItem item={item} onNavigate={onClose}/>}
                        {item.children && (
                            <div className="mt-1 space-y-1">
                                {item.children.map(child => (
                                    <NavItem key={child.to} item={child} onNavigate={onClose} nested={true}/>
                                ))}
                            </div>
                        )}
                    </div>
                ))}
            </nav>
        </aside>
    </>
    );
};

export default Sidebar;
