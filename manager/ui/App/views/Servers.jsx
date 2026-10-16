import React, {useState} from "react";
import Panel from "../components/Panel";
import Button from "../components/Button";
import nodes from "../../api/resources/nodes";
import {setSelectedNode} from "../../api/node";

// The fleet: every server at once, which is the one view the manager has that no
// single server could produce.
const Servers = ({fleet, selected, onSelect, isAdmin}) => {
    const [busy, setBusy] = useState("");
    const [version, setVersion] = useState("");

    const act = async (label, action) => {
        setBusy(label);
        try {
            await action();
        } finally {
            setBusy("");
        }
    };

    return (
        <Panel
            title="Servers"
            actions={isAdmin
                ? <div className="flex gap-2 items-center">
                    <input
                        type="text"
                        placeholder="Factorio version, e.g. 2.1.22"
                        className="shadow appearance-none border py-2 px-3 text-black"
                        value={version}
                        onChange={event => setVersion(event.target.value)}
                    />
                    <a href={nodes.bundleURL} className="bg-gray-light accentuated text-black font-bold py-2 px-4">
                        Download every save as one archive
                    </a>
                    <Button onClick={() => act("sync", () => nodes.sync())} isLoading={busy === "sync"}>
                        Push topology and mods
                    </Button>
                </div>
                : null}
            content={
                <table className="w-full text-left">
                    <thead>
                    <tr className="text-gray-light">
                        <th className="pr-4">Server</th>
                        <th className="pr-4">State</th>
                        <th className="pr-4">Version</th>
                        <th className="pr-4">Players</th>
                        <th className="pr-4">Tick</th>
                        <th/>
                    </tr>
                    </thead>
                    <tbody>
                    {fleet?.map(server => (
                        <tr key={server.id} className={server.id === selected ? "text-orange" : ""}>
                            <td className="pr-4 py-1">
                                {server.name}
                                {server.id !== selected &&
                                    <button
                                        className="ml-2 text-gray-light underline"
                                        onClick={() => { setSelectedNode(server.id); onSelect(server.id); }}
                                    >view</button>}
                            </td>
                            <td className="pr-4 py-1">
                                {!server.reachable
                                    ? <span className="text-red-light">unreachable</span>
                                    : server.running
                                        ? <span className="text-green-light">running</span>
                                        : <span className="text-red-light">stopped</span>}
                                {server.error && <span className="text-gray-light text-xs"> ({server.error})</span>}
                            </td>
                            <td className="pr-4 py-1">{server.version || "-"}</td>
                            <td className="pr-4 py-1">
                                {server.players?.length
                                    ? server.players.map(player => player.name).join(", ")
                                    : "-"}
                            </td>
                            <td className="pr-4 py-1">{server.tick ?? "-"}</td>
                            <td className="py-1">
                                {isAdmin && server.reachable &&
                                    <div className="flex gap-1">
                                        {server.running
                                            ? <>
                                                <Button size="sm" type="danger"
                                                        isLoading={busy === server.id + "stop"}
                                                        onClick={() => act(server.id + "stop", () => nodes.stop(server.id))}>
                                                    Stop
                                                </Button>
                                                <Button size="sm"
                                                        isLoading={busy === server.id + "restart"}
                                                        onClick={() => act(server.id + "restart", () => nodes.restart(server.id))}>
                                                    Restart
                                                </Button>
                                            </>
                                            : <Button size="sm" type="success"
                                                      isLoading={busy === server.id + "start"}
                                                      onClick={() => act(server.id + "start", () => nodes.start(server.id))}>
                                                Start
                                            </Button>}
                                        {version &&
                                            <Button size="sm"
                                                    isLoading={busy === server.id + "version"}
                                                    onClick={() => act(server.id + "version", () => nodes.setVersion(server.id, version))}>
                                                Use {version}
                                            </Button>}
                                    </div>}
                            </td>
                        </tr>
                    ))}
                    </tbody>
                </table>
            }
        />
    );
};

export default Servers;
