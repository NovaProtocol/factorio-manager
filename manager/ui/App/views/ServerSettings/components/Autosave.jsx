import React, {useEffect, useState} from "react";
import Panel from "../../../components/Panel";
import Button from "../../../components/Button";
import fleet from "../../../../api/resources/fleet";

// The fleet's autosave.
//
// The manager saves the world, not the game: six servers each autosaving on their own timer are six
// different moments of one world, which is what the manager's save cycle exists to prevent. This is
// how often the manager takes an archive, and zero means it never does it on its own.
const Autosave = () => {
    const [status, setStatus] = useState(null);
    const [minutes, setMinutes] = useState("");
    const [saving, setSaving] = useState(false);
    const [saved, setSaved] = useState(false);

    const load = () => fleet.saveStatus().then(state => {
        setStatus(state);
        setMinutes(String(state.interval_minutes ?? 0));
    });

    useEffect(() => {
        load();
    }, []);

    const save = () => {
        setSaving(true);
        setSaved(false);
        fleet.setSaveSchedule(parseInt(minutes, 10) || 0)
            .then(load)
            .then(() => setSaved(true))
            .finally(() => setSaving(false));
    };

    return (
        <Panel
            className="mb-6"
            title="Autosave"
            content={
                <>
                    <div className="flex items-center mb-2">
                        <span className="w-64 shrink-0">Every (minutes, 0 is off)</span>
                        <input className="shadow appearance-none border py-1 px-2 text-black mr-2 w-24"
                               value={minutes}
                               onChange={event => setMinutes(event.target.value)}/>
                        <Button size="sm" isLoading={saving} onClick={save}>Save</Button>
                        {saved && <span className="ml-2 text-xs text-green">saved</span>}
                    </div>

                    <p className="text-sm text-gray-light">
                        Last saved: {status && status.last_saved_at
                            ? new Date(status.last_saved_at).toLocaleString()
                            : "never"}
                        {status && status.last_archive ? ` · ${status.last_archive}` : ""}
                    </p>
                </>
            }
        />
    );
};

export default Autosave;
