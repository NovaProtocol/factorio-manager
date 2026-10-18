import React, {useEffect, useState} from "react";
import Panel from "../../../components/Panel";
import Button from "../../../components/Button";
import ConfirmDialog from "../../../components/ConfirmDialog";
import {Dropdown} from "../../../components/SettingsControls";
import savesResource from "../../../../api/resources/saves";

// Loading a world: what each server opens, and the load itself.
//
// The archive decides what the world is; this decides which file each of the six reads it from.
// They are separate questions because a server's own save can legitimately be ahead of the copy
// the archive holds for it -- the newest autosave after a long session, or the plain save a
// conversion cut its planet into -- and the manager cannot know which of them the owner wants.
// So the choice is stated here, per server, rather than inferred.
const LoadWorld = ({save}) => {
    const [targets, setTargets] = useState(null);
    const [busy, setBusy] = useState("");
    const [confirming, setConfirming] = useState(false);
    const [result, setResult] = useState(null);

    const load = () => savesResource.loadTargets()
        .then(setTargets)
        .catch(() => setTargets([]));

    useEffect(() => {
        setResult(null);
        setTargets(null);
        load();
    }, [save]);

    const choose = (id, choice) => {
        setBusy(id);
        savesResource.setLoadTarget({id, choice})
            .then(load)
            .finally(() => setBusy(""));
    };

    const loadWorld = () => {
        setBusy("load");
        setResult(null);
        return savesResource.load(save)
            .then(setResult)
            .finally(() => setBusy(""));
    };

    // A server with nothing stored for it opens the archive's own copy, and the API says so
    // rather than storing a third state.
    const choiceOf = target => target.choice || 'archive';

    return (
        <>
            <ConfirmDialog
                title={`Load ${save}?`}
                confirmLabel="Load it"
                isOpen={confirming}
                close={() => setConfirming(false)}
                onSuccess={loadWorld}
                content={
                    <>
                        <p className="mb-3">
                            Every server is stopped <span className="text-dirty-white">without saving</span>, because a
                            server saving on its way down would put the world being replaced straight back over the one
                            being loaded. What is running now and has not been saved is what gets lost.
                        </p>
                        <p>
                            Then this archive's save goes back to each server and every server opens the file chosen
                            below, which is not always the one from this archive.
                        </p>
                    </>
                }
            />

            <Panel
                className="mb-4"
                title={`Load ${save}`}
                actions={
                    <Button size="sm" isLoading={busy === "load"} onClick={() => setConfirming(true)}>
                        Load the world
                    </Button>
                }
                content={
                    <>
                        <p className="mb-4 text-gray-light">
                            What each server opens when this world is loaded. This is about the file, not about the
                            world: the archive is put back on all six either way.
                        </p>

                        <table className="w-full">
                            <thead>
                            <tr className="text-left py-1 text-gray-light">
                                <th className="pr-4">Server</th>
                                <th className="pr-4">Opens</th>
                                <th>Holds</th>
                            </tr>
                            </thead>
                            <tbody>
                            {!targets &&
                                <tr>
                                    <td colSpan={3} className="text-gray-light">Reading what each server holds ...</td>
                                </tr>}
                            {targets && targets.map(target => (
                                <tr key={target.id}>
                                    <td className="pr-4 py-1">{target.id}</td>
                                    <td className="pr-4 py-1">
                                        <Dropdown
                                            value={choiceOf(target)}
                                            disabled={busy === target.id || Boolean(target.error)}
                                            onChange={choice => choose(target.id, choice)}
                                            options={[
                                                {value: 'archive', label: `From this archive (${target.id}.zip)`},
                                                {value: 'latest', label: 'Load latest'},
                                                // The archive's own copy is the choice above, so it is not
                                                // offered twice.
                                                ...(target.saves || [])
                                                    .filter(name => name !== `${target.id}.zip`)
                                                    .map(name => ({value: name, label: name})),
                                            ]}/>
                                    </td>
                                    <td className="py-1 text-gray-light">
                                        {target.error
                                            ? <span className="text-red-light">{target.error}</span>
                                            : (target.saves || []).join(", ") || "No saves on this server."}
                                    </td>
                                </tr>
                            ))}
                            </tbody>
                        </table>

                        {result &&
                            <div className="mt-4 text-sm">
                                <div className="text-gray-light">Each server opened:</div>
                                {Object.entries(result.opened || {}).map(([server, file]) => (
                                    <div key={server}>
                                        <span className="text-gray-light">{server}: </span>{file}
                                    </div>
                                ))}
                                {Object.entries(result.started || {})
                                    .filter(([, answer]) => answer !== "ok")
                                    .map(([server, answer]) => (
                                        <div key={server} className="text-red-light">
                                            {server} did not start: {answer}
                                        </div>
                                    ))}
                            </div>}
                    </>
                }
            />
        </>
    );
};

export default LoadWorld;
