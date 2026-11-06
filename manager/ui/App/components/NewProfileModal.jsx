import React, {useState} from "react";
import Modal from "./Modal";
import Button from "./Button";
import Field from "./Field";
import Dropzone from "./Dropzone";
import {useProfile} from "../context/ProfileContext";

const NewProfileModal = ({isOpen, close, onCreated}) => {
    const {importProfile} = useProfile();
    const [mode, setMode] = useState("import");
    const [kind, setKind] = useState("multi");
    const [name, setName] = useState("");
    const [file, setFile] = useState(null);
    const [busy, setBusy] = useState(false);
    const [progress, setProgress] = useState(0);
    const [error, setError] = useState(null);

    const reset = () => {
        setMode("import");
        setKind("multi");
        setName("");
        setFile(null);
        setBusy(false);
        setProgress(0);
        setError(null);
    };

    const dismiss = () => {
        if (busy) {
            return;
        }
        reset();
        close();
    };

    const submit = async () => {
        if (mode !== "import" || !name.trim() || !file) {
            return;
        }
        setBusy(true);
        setError(null);
        try {
            await importProfile(name.trim(), file, kind, setProgress);
            const created = name.trim();
            reset();
            close();
            onCreated(created);
        } catch (err) {
            setError(err?.response?.data || "The world could not be imported.");
        } finally {
            setBusy(false);
        }
    };

    return (
        <Modal
            title="New profile"
            isOpen={isOpen}
            content={
                <>
                    <div className="grid gap-3 md:grid-cols-2">
                        <button type="button"
                                className={`text-left p-4 border ${mode === "import" ? "border-orange" : "border-gray-light"}`}
                                onClick={() => setMode("import")}>
                            <p className="text-dirty-white font-bold">Import from save</p>
                            <p className="hint mt-1">Bring an existing Factorio world into a new profile.</p>
                        </button>
                        <button type="button"
                                className="text-left p-4 border border-gray-light opacity-50 cursor-not-allowed"
                                aria-disabled="true">
                            <p className="text-dirty-white font-bold">Make new save</p>
                            <p className="hint mt-1">Planned, not implemented yet.</p>
                        </button>
                    </div>

                    {mode === "import" ? (
                        <div className="mt-4">
                            <p className="text-dirty-white font-bold mb-2">Profile type</p>
                            <div className="grid gap-3 md:grid-cols-2">
                                <button type="button"
                                        className={`text-left p-4 border ${kind === "multi" ? "border-orange" : "border-gray-light"}`}
                                        onClick={() => setKind("multi")}>
                                    <p className="text-dirty-white font-bold">Multi Server</p>
                                    <p className="hint mt-1">
                                        The save is split into a fleet. Includes the connector, runtime
                                        pages and shared research.
                                    </p>
                                </button>
                                <button type="button"
                                        className={`text-left p-4 border ${kind === "single" ? "border-orange" : "border-gray-light"}`}
                                        onClick={() => setKind("single")}>
                                    <p className="text-dirty-white font-bold">Single Server</p>
                                    <p className="hint mt-1">
                                        One ordinary Factorio instance with the connector in solo mode.
                                        No fleet conversion, planet connectors or runtime pages.
                                    </p>
                                </button>
                            </div>
                            <div className="mt-4">
                                <Field label="Profile name" hint="Lowercase letters, digits and hyphens.">
                                    <input className="form-control" value={name}
                                           placeholder="my-world"
                                           onChange={event => setName(event.target.value)}/>
                                </Field>
                            </div>
                            <Dropzone file={file} onFile={setFile} disabled={busy}/>
                            {busy && (
                                <p className="hint mt-2">
                                    {kind === "single" ? "Uploading the world…" : "Uploading and converting…"} {progress}%
                                </p>
                            )}
                        </div>
                    ) : (
                        <div className="mt-4 border border-gray-light p-4">
                            <p className="text-orange font-bold">Not implemented yet</p>
                            <p className="hint mt-1">
                                This is planned but not a priority. It needs decisions around edge
                                cases such as a world where only Nauvis is unlocked. No guarantee
                                that this version will create a new save.
                            </p>
                        </div>
                    )}

                    {error && <p className="mt-3 text-red-light">{error}</p>}
                </>
            }
            actions={<>
                <Button size="sm" className="mr-2" onClick={dismiss} isDisabled={busy}>Cancel</Button>
                <Button size="sm" type="success" isLoading={busy}
                        isDisabled={mode !== "import" || !name.trim() || !file}
                        onClick={submit}>
                    Import profile
                </Button>
            </>}
        />
    );
};

export default NewProfileModal;
