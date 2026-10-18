import React from "react";
import Panel from "../../../components/Panel";

// The connector mod, on its own.
//
// This is the mod the whole fleet depends on: it routes a player to the server that owns the
// surface they are looking at, it is how the manager learns where anybody is, and it is what
// holds the join rule. It is not another entry in the list to be toggled -- turning it off
// breaks routing for everyone -- so it is shown as what it is: installed, enabled, pinned by
// the manager, and not something the page can turn off.
const CONNECTOR = "server-connector-mod";

const ConnectorPanel = ({installedMods}) => {
    const mod = (installedMods || []).find(entry => entry.name === CONNECTOR);

    return (
        <Panel
            className="mb-4"
            title="Server Connector"
            content={
                <>
                    <p className="mb-2">
                        <span className={mod ? "text-green" : "text-red-light"}>
                            {mod ? "Installed and enabled" : "Not installed"}
                        </span>
                    </p>

                    <p className="mb-2 text-gray-light">
                        {mod ? `${mod.name} ${mod.version}` : CONNECTOR}
                        {mod && ` (manager pins ${mod.version})`}
                    </p>

                    <p className="mb-4 text-gray-light">from the GitHub release</p>

                    <div className="mb-4">
                        <a className="mr-4"
                           href={`https://github.com/NovaProtocol/${CONNECTOR}/releases`}
                           target="_blank" rel="noreferrer">
                            Download
                        </a>
                        <a href={`https://mods.factorio.com/mod/${CONNECTOR}`}
                           target="_blank" rel="noreferrer">
                            Mod portal
                        </a>
                    </div>

                    <p className="text-gray-light">
                        Pinned by the manager: it is drawn fresh from its release on every
                        start, and cannot be disabled or removed.
                    </p>
                </>
            }
        />
    );
};

export default ConnectorPanel;
