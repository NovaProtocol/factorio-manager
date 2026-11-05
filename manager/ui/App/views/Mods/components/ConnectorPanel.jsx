import React from "react";
import {FontAwesomeIcon} from "@fortawesome/react-fontawesome";
import {faCheck, faTimes} from "@fortawesome/free-solid-svg-icons";
import Panel from "../../../components/Panel";

// The connector mod, on its own, in the shape the manager's other required mod gets.
//
// It is the mod the whole fleet depends on: it routes a player to the server that owns the
// surface they are looking at, it is how the manager learns where anybody is, and it holds
// the join rule. So it is shown for what it is -- pinned, and not something the page can
// turn off -- rather than as one more row in the list that can be toggled away.
const CONNECTOR = "server-connector-mod";

const ConnectorPanel = ({installedMods, serverRunning}) => {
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
                <div className="flex flex-wrap items-start justify-between gap-4">
                    <div className="flex flex-wrap items-center min-w-0 flex-1">
                        <FontAwesomeIcon className={state.className} icon={enabled ? faCheck : faTimes}/>
                        <span className={`ml-2 whitespace-nowrap font-bold ${state.className}`}>{state.text}</span>
                        {installed &&
                            <span className="ml-2 whitespace-nowrap text-gray-light">{CONNECTOR} {mod.version}</span>
                        }
                        {installed &&
                            <span className="ml-2 whitespace-nowrap text-gray-light">(manager pins {mod.version})</span>
                        }
                        <span className="ml-2 whitespace-nowrap text-gray-light">from the GitHub release</span>
                    </div>
                    <div className="text-right max-w-sm">
                        <div className="flex items-center">
                            <a className="mr-2 bg-gray-light py-1 px-2 hover:glow-orange hover:bg-orange inline-block accentuated text-black font-bold"
                               href={release}>Download</a>
                            <a className="bg-gray-light py-1 px-2 hover:glow-orange hover:bg-orange inline-block accentuated text-black font-bold"
                               href={`https://mods.factorio.com/mod/${CONNECTOR}`}
                               target="_blank"
                               rel="noreferrer">Mod portal</a>
                        </div>
                        <div className="mt-2 text-xs text-gray-light">
                            Pinned by the manager: it is drawn fresh from its release on every
                            start, and cannot be disabled or removed.
                        </div>
                        {serverRunning &&
                            <div className="mt-1 text-xs text-gray-light">
                                Stop the server to change this.
                            </div>
                        }
                    </div>
                </div>
            }
        />
    );
};

export default ConnectorPanel;
