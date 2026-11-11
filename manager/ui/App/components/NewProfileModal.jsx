import React, {useState} from "react";
import Modal from "./Modal";
import Button from "./Button";
import Field from "./Field";
import Dropzone from "./Dropzone";
import {useProfile} from "../context/ProfileContext";

const NewProfileModal = ({isOpen, close, onCreated}) => {
    const {importProfile, createWorld} = useProfile();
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
        if (!name.trim() || (mode === "import" && !file)) {
            return;
        }
        setBusy(true);
        setError(null);
        try {
            const createdName = name.trim();
            if (mode === "new") {
                await createWorld(createdName, kind);
            } else {
                await importProfile(createdName, file, kind, setProgress);
            }
            reset();
            close();
            onCreated(createdName);
        } catch (err) {
            setError(err?.response?.data || (mode === "new"
                ? "The new world profile could not be created."
                : "The world could not be imported."));
        } finally {
            setBusy(false);
        }
    };

    const canSubmit = Boolean(name.trim()) && (mode === "new" || Boolean(file));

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
                                className={`text-left p-4 border ${mode === "new" ? "border-orange" : "border-gray-light"}`}
                                onClick={() => setMode("new")}>
                            <p className="text-dirty-white font-bold">Make new save</p>
                            <p className="hint mt-1">Create a fresh Solo world and let the server generate it.</p>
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
                                <Field label="Profile name" hint="Lowercase letters, digits, hyphens and underscores.">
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
                        <div className="mt-4">
                            <p className="text-dirty-white font-bold mb-2">Profile type</p>
                            <div className="grid gap-3 md:grid-cols-2">
                                <button type="button"
                                        className={`text-left p-4 border ${kind === "multi" ? "border-orange" : "border-gray-light"}`}
                                        onClick={() => setKind("multi")}>
                                    <p className="text-dirty-white font-bold">Multi Server</p>
                                    <p className="hint mt-1">
                                        Generate one world, then convert it into the six-server fleet.
                                        Every planet surface is pre-created.
                                    </p>
                                </button>
                                <button type="button"
                                        className={`text-left p-4 border ${kind === "single" ? "border-orange" : "border-gray-light"}`}
                                        onClick={() => setKind("single")}>
                                    <p className="text-dirty-white font-bold">Single Server</p>
                                    <p className="hint mt-1">
                                        One ordinary Factorio instance. The server generates the save
                                        on its first start.
                                    </p>
                                </button>
                            </div>
                            <div className="mt-4">
                                <Field label="Profile name" hint="Lowercase letters, digits, hyphens and underscores.">
                                    <input className="form-control" value={name}
                                           placeholder="my-new-world"
                                           onChange={event => setName(event.target.value)}/>
                                </Field>
                            </div>
                            <p className="hint mt-2">
                                {kind === "multi"
                                    ? "The manager generates a source world with the fleet mods, creates every planet surface, and converts the result into six saves. This can take a little while."
                                    : "No save upload is needed. Start the profile after it is created and the Solo server generates the world."}
                            </p>
                            {busy && <p className="hint mt-2">
                                {kind === "multi" ? "Generating and converting the world…" : "Creating the profile…"}
                            </p>}
                        </div>
                    )}

                    {error && <p className="mt-3 text-red-light">{error}</p>}
                </>
            }
            actions={<>
                <Button size="sm" className="mr-2" onClick={dismiss} isDisabled={busy}>Cancel</Button>
                <Button size="sm" type="success" isLoading={busy}
                        isDisabled={!canSubmit}
                        onClick={submit}>
                    {mode === "new" ? "Create profile" : "Import profile"}
                </Button>
            </>}
        />
    );
};

export default NewProfileModal;
