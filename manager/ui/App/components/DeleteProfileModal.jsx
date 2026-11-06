import React, {useEffect, useState} from "react";
import Modal from "./Modal";
import Button from "./Button";
import Field from "./Field";
import profilesResource from "../../api/resources/profiles";

const digits = value => value.replace(/\D/g, "").slice(0, 8);

const DeleteProfileModal = ({profile, close, onDeleted}) => {
    const [challenge, setChallenge] = useState(null);
    const [typed, setTyped] = useState("");
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState(null);

    useEffect(() => {
        if (!profile) {
            return;
        }
        let live = true;
        setChallenge(null);
        setTyped("");
        setError(null);
        profilesResource.deleteChallenge(profile)
            .then(answer => live && setChallenge(answer))
            .catch(err => live && setError(err?.response?.data || "Could not create a delete code."));
        return () => {
            live = false;
        };
    }, [profile]);

    const remove = async () => {
        if (!challenge || typed !== challenge.code) {
            return;
        }
        setBusy(true);
        setError(null);
        try {
            await profilesResource.remove(profile, typed);
            close();
            onDeleted(profile);
        } catch (err) {
            setError(err?.response?.data || "The profile could not be deleted.");
        } finally {
            setBusy(false);
        }
    };

    return (
        <Modal
            title={`Delete ${profile || "profile"}?`}
            isOpen={!!profile}
            content={
                <>
                    <p className="text-red-light">
                        This removes every save, autosave, mod, setting and runtime file in this
                        profile. It cannot be undone.
                    </p>
                    {challenge ? (
                        <>
                            <p className="hint mt-4">Type this code to confirm:</p>
                            <p className="text-3xl tracking-[0.35em] text-dirty-white my-2">
                                {challenge.code}
                            </p>
                            <Field label="Confirmation code">
                                <input className="form-control" inputMode="numeric" maxLength={8}
                                       placeholder="8 digits"
                                       value={typed}
                                       onChange={event => setTyped(digits(event.target.value))}/>
                            </Field>
                        </>
                    ) : (
                        !error && <p className="hint mt-4">Creating a confirmation code…</p>
                    )}
                    {error && <p className="mt-3 text-red-light">{error}</p>}
                </>
            }
            actions={<>
                <Button size="sm" className="mr-2" isDisabled={busy} onClick={close}>Cancel</Button>
                <Button size="sm" type="danger" isLoading={busy}
                        isDisabled={!challenge || typed !== challenge.code}
                        onClick={remove}>
                    Delete profile
                </Button>
            </>}
        />
    );
};

export default DeleteProfileModal;
