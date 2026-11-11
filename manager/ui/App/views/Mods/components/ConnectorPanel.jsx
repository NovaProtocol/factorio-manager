import React from "react";
import {FontAwesomeIcon} from "@fortawesome/react-fontawesome";
import {faCheck, faTimes} from "@fortawesome/free-solid-svg-icons";
import Panel from "../../../components/Panel";

// The connector mod, on its own, in the shape the manager's other required mod gets.
//
// It routes a player to the server that owns the surface they are looking at, it is how
// the manager learns where anybody is, and it holds the join rule. It cannot be removed,
// but the operator can switch it off while every server is stopped.
const CONNECTOR = "server-connector-mod";

const ConnectorPanel = ({installedMods, onToggle, toggleDisabled = false}) => {
    const mod = (installedMods || []).find(entry => entry.name === CONNECTOR);

    const installed = Boolean(mod);
    const enabled = installed && mod.enabled;

    const state = !installed
        ? {text: "Not installed", className: "text-red"}
        : enabled
            ? {text: "Installed and enabled", className: "text-green"}
            : {text: "Installed but disabled", className: "text-orange"};

    const release = mod
        ? `https://github.com/NovaProtocol/${CONNECTOR}/releases/download/v${mod.version}/${CONNECTOR}_${mod.version}.zip`
        : `https://github.com/NovaProtocol/${CONNECTOR}/releases`;

    return (
        <Panel
            title="Server Connector"
            className="mb-6"
            content={
                <div className="space-y-3">
                    <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                        <FontAwesomeIcon className={state.className} icon={enabled ? faCheck : faTimes}/>
                        <span className={`font-bold ${state.className}`}>{state.text}</span>
                        {installed && (
                            <>
                                <span className="text-gray-light">{CONNECTOR} {mod.version}</span>
                                <span className="text-gray-light">(manager pins {mod.version})</span>
                            </>
                        )}
                        <span className="text-gray-light">from the GitHub release</span>
                    </div>
                    <p className="hint">
                        Pinned by the manager: it is drawn fresh from its release on every start,
                        and cannot be removed. Disable it only while every server is stopped.
                    </p>
                    <div className="flex flex-wrap items-center gap-2">
                        <button className={`bg-gray-light py-1 px-2 inline-block accentuated text-black font-bold ${toggleDisabled ? "opacity-50 cursor-not-allowed" : "hover:glow-orange hover:bg-orange"}`}
                                onClick={toggleDisabled ? undefined : onToggle}>
                            {enabled ? "Disable" : "Enable"}
                        </button>
                        <a className="bg-gray-light py-1 px-2 hover:glow-orange hover:bg-orange inline-block accentuated text-black font-bold"
                           href={release}>Download</a>
                        <a className="bg-gray-light py-1 px-2 hover:glow-orange hover:bg-orange inline-block accentuated text-black font-bold"
                           href={`https://mods.factorio.com/mod/${CONNECTOR}`}
                           target="_blank"
                           rel="noreferrer">Mod portal</a>
                    </div>
                </div>
            }
        />
    );
};

export default ConnectorPanel;
