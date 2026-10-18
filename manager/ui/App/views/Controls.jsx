import React, {useState} from "react";
import Panel from "../components/Panel";
import Button from "../components/Button";
import ConfirmDialog from "../components/ConfirmDialog";
import fleet from "../../api/resources/fleet";

// The world's controls.
//
// The fleet is one world, so a control is about all of it: saving and stopping the world is
// six servers stopping together, and killing it is six servers dropping what they have.
const Controls = ({board, isAdmin}) => {
    const [busy, setBusy] = useState("");
    const [confirm, setConfirm] = useState(null);
    const [result, setResult] = useState(null);

    const running = (board || []).filter(server => server.running).length;
    const total = (board || []).length;
    const paused = (board || []).some(server => server.paused);

    const act = async (label, action) => {
        setBusy(label);
        try {
            setResult({label, servers: await action()});
        } finally {
            setBusy("");
        }
    };

    return (
        <>
            <Panel
                className="mb-6"
                title="The world"
                content={
                    <>
                        <p className="mb-4">
                            {running} of {total} servers running{paused ? ", paused" : ""}.
                            Everything here acts on all of them.
                        </p>

                        {isAdmin &&
                            <div className="flex flex-wrap gap-3">
                                <Button isLoading={busy === "start"} onClick={() => act("start", () => fleet.start())}>
                                    Start
                                </Button>
                                <Button isLoading={busy === "stop"} onClick={() => act("stop", () => fleet.stop())}>
                                    Save and stop
                                </Button>
                                <Button isLoading={busy === "pause"}
                                        onClick={() => act("pause", () => fleet.pause(!paused))}>
                                    {paused ? "Resume" : "Pause"}
                                </Button>
                                <Button type="danger" onClick={() => setConfirm(true)}>
                                    Kill without saving
                                </Button>
                            </div>
                        }

                        {result &&
                            <div className="mt-4 text-sm">
                                <div className="text-gray-light">{result.label}:</div>
                                {Object.entries(result.servers || {}).map(([server, answer]) => (
                                    <div key={server}>
                                        <span className="text-gray-light">{server}: </span>{answer}
                                    </div>
                                ))}
                            </div>
                        }
                    </>
                }
            />

            <Panel
                title="The servers"
                content={
                    <table className="w-full">
                        <thead>
                        <tr className="text-left py-1 text-gray-light">
                            <th className="pr-4">Server</th>
                            <th className="pr-4">Running</th>
                            <th className="pr-4">Paused</th>
                            <th className="pr-4">Kind</th>
                            <th className="pr-4">Destinations</th>
                            <th className="pr-4">Mod</th>
                        </tr>
                        </thead>
                        <tbody>
                        {(board || []).map(server => (
                            <tr key={server.id}>
                                <td className="pr-4 py-1">{server.id}</td>
                                <td className="pr-4 py-1">{server.running ? "yes" : "no"}</td>
                                <td className="pr-4 py-1">{server.paused ? "yes" : "-"}</td>
                                <td className="pr-4 py-1">{server.kind || "-"}</td>
                                <td className="pr-4 py-1">{server.destinations ?? "-"}</td>
                                <td className="pr-4 py-1">
                                    {(server.installed_mods || []).map(mod => `${mod.name} ${mod.version}`).join(", ") || "-"}
                                </td>
                            </tr>
                        ))}
                        {(!board || board.length === 0) &&
                            <tr><td colSpan={6} className="text-gray-light">No server has answered yet.</td></tr>}
                        </tbody>
                    </table>
                }
            />

            <ConfirmDialog
                title="Kill the world without saving?"
                content={<p>
                    Every server stops immediately and nothing is saved, deliberately: five
                    servers saving while one is missing is a world that has moved on without a
                    part of itself, and losing the ticks since the last save is the lesser thing.
                </p>}
                isOpen={confirm === true}
                close={() => setConfirm(null)}
                confirmLabel="Kill it"
                onSuccess={() => act("kill", () => fleet.kill())}
            />
        </>
    );
};

export default Controls;
