import React, {useEffect, useState} from "react";
import Modal from "./Modal";
import Button from "./Button";
import Field from "./Field";
import profilesResource from "../../api/resources/profiles";

const RenameProfileModal = ({profile, close, onRenamed}) => {
    const [name, setName] = useState(profile || "");
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState(null);

    useEffect(() => {
        setName(profile || "");
        setError(null);
    }, [profile]);

    const submit = async () => {
        if (!name.trim()) {
            return;
        }
        setBusy(true);
        setError(null);
        try {
            await profilesResource.rename(profile, name.trim());
            close();
            onRenamed(name.trim());
        } catch (err) {
            setError(err?.response?.data || "The profile could not be renamed.");
        } finally {
            setBusy(false);
        }
    };

    return (
        <Modal
            title={`Rename ${profile}`}
            isOpen={!!profile}
            content={
                <>
                    <Field label="New name" hint="Lowercase letters, digits, hyphens and underscores.">
                        <input className="form-control" value={name}
                               onChange={event => setName(event.target.value)}/>
                    </Field>
                    {error && <p className="mt-3 text-red-light">{error}</p>}
                </>
            }
            actions={<>
                <Button size="sm" className="mr-2" isDisabled={busy} onClick={close}>Cancel</Button>
                <Button size="sm" type="success" isLoading={busy}
                        isDisabled={!name.trim() || name.trim() === profile}
                        onClick={submit}>
                    Rename
                </Button>
            </>}
        />
    );
};

export default RenameProfileModal;
