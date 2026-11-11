import React from "react";
import Panel from "../../../components/Panel";

const BUILT_INS = [
    {name: "server-connector-mod", title: "Server Connector"},
    {name: "udp-net", title: "UDP Net"},
    {name: "multi-manager-debug", title: "Server Manager Debug Mod"},
];

const BuiltInModsPanel = ({installedMods}) => {
    const byName = Object.fromEntries((installedMods || []).map(mod => [mod.name, mod]));

    return (
        <Panel
            title="Built-in Mods"
            description="Manager-owned mods. Their versions are pinned and they cannot be deleted from this page."
            className="mb-6"
            flush={true}
            content={
                <div className="overflow-x-auto w-full">
                    <table className="w-full">
                        <thead>
                            <tr>
                                <th className="table-head">Name</th>
                                <th className="table-head">Mod Version</th>
                                <th className="table-head">Factorio Version</th>
                            </tr>
                        </thead>
                        <tbody>
                            {BUILT_INS.map(item => {
                                const mod = byName[item.name];
                                return (
                                    <tr key={item.name}>
                                        <td className="table-cell">
                                            <span className="text-dirty-white">{mod?.title || item.title}</span>
                                            <span className="ml-2 text-gray-light">{item.name}</span>
                                        </td>
                                        <td className="table-cell">{mod?.version || "—"}</td>
                                        <td className="table-cell">{mod?.factorio_version || "—"}</td>
                                    </tr>
                                );
                            })}
                        </tbody>
                    </table>
                </div>
            }
        />
    );
};

export default BuiltInModsPanel;
