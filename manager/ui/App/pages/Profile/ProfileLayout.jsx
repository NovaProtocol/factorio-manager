import React, {useMemo, useState} from "react";
import {Outlet, useNavigate} from "react-router-dom";
import Page from "../../components/Page";
import Panel from "../../components/Panel";
import Button from "../../components/Button";
import Modal from "../../components/Modal";
import ConfirmDialog from "../../components/ConfirmDialog";
import Field from "../../components/Field";
import Tabs from "../../components/Tabs";
import {useAuth} from "../../context/AuthContext";
import {useFleet} from "../../context/FleetContext";
import {useProfile} from "../../context/ProfileContext";

const ProfileLayout = () => {
    const {user} = useAuth();
    const fleet = useFleet();
    const {profiles, active, create, activate, remove, importProfile} = useProfile();
    const navigate = useNavigate();
    const isAdmin = user?.role === "admin";

    const [selected, setSelected] = useState("");
    const [creating, setCreating] = useState(false);
    const [importing, setImporting] = useState(false);
    const [deleting, setDeleting] = useState(null);
    const [switching, setSwitching] = useState(null);
    const [confirmSwitch, setConfirmSwitch] = useState(false);
    const [error, setError] = useState(null);
    const [busy, setBusy] = useState(false);
    const [progress, setProgress] = useState(0);

    const [form, setForm] = useState({name: "", file: null});

    const options = useMemo(() => profiles.map(profile => profile.name), [profiles]);
    const current = selected || active?.name || "";

    const openCreate = () => {
        setForm({name: "", file: null});
        setError(null);
        setCreating(true);
    };

    const openImport = () => {
        setForm({name: "", file: null});
        setError(null);
        setProgress(0);
        setImporting(true);
    };

    const doCreate = async () => {
        setBusy(true);
        setError(null);
        try {
            await create(form.name.trim());
            setCreating(false);
            window.flash("Profile created.", "green");
        } catch (err) {
            setError(err?.response?.data || "Could not create the profile.");
        } finally {
            setBusy(false);
        }
    };

    const doImport = async () => {
        if (!form.file) {
            setError("Choose a save file first.");
            return;
        }
        setBusy(true);
        setError(null);
        try {
            await importProfile(form.name.trim(), form.file, setProgress);
            setImporting(false);
            navigate("/profile/autosaves");
            window.flash("World imported.", "green");
        } catch (err) {
            setError(err?.response?.data || "Could not import the world.");
        } finally {
            setBusy(false);
        }
    };

    const doSwitch = async () => {
        setBusy(true);
        setError(null);
        try {
            await activate(current);
            setConfirmSwitch(false);
            await fleet.refresh();
            window.flash(`Now on ${current}.`, "green");
        } catch (err) {
            setError(err?.response?.data || "Could not switch profiles.");
        } finally {
            setBusy(false);
        }
    };

    const doDelete = async () => {
        setBusy(true);
        try {
            await remove(deleting);
            setDeleting(null);
            window.flash("Profile deleted.", "green");
        } catch (err) {
            setError(err?.response?.data || "Could not delete the profile.");
        } finally {
            setBusy(false);
        }
    };

    const tabs = [
        {label: "Mods", to: "/profile/mods"},
        {label: "Server settings", to: "/profile/settings"},
        {label: "Game settings", to: "/profile/game-settings"},
        {label: "Autosaves", to: "/profile/autosaves"},
        {label: "Advanced", to: "/profile/advanced"},
    ];

    return (
        <Page title="Profile" description="The mods, settings and saves that make up the active world.">
            <Panel
                title="Active profile"
                content={
                    <>
                        <div className="flex flex-wrap items-end gap-3">
                            <Field label="Profile" className="min-w-64">
                                <select className="form-control" value={current} disabled={!isAdmin || profiles.length === 0}
                                        onChange={event => setSelected(event.target.value)}>
                                    {profiles.length === 0 && <option value="">No profiles</option>}
                                    {profiles.map(profile => (
                                        <option key={profile.name} value={profile.name}>
                                            {profile.name}{profile.active ? " (active)" : ""}
                                        </option>
                                    ))}
                                </select>
                            </Field>

                            {isAdmin && current && current !== active?.name && (
                                <Button isLoading={busy}
                                        onClick={() => fleet.anyRunning ? setConfirmSwitch(true) : doSwitch()}>
                                    Switch
                                </Button>
                            )}
                            {isAdmin && (
                                <>
                                    <Button type="success" onClick={openCreate}>New profile</Button>
                                    <Button onClick={openImport}>Import world</Button>
                                    <Button type="danger" isDisabled={!current || current === active?.name}
                                            onClick={() => setDeleting(current)}>Delete</Button>
                                </>
                            )}
                        </div>

                        {active && (
                            <p className="mt-3 text-sm text-gray-light">
                                {active.mods} mods · {active.live_saves} live saves · {active.autosaves} autosaves
                            </p>
                        )}
                        {error && <p className="mt-3 text-red-light">{error}</p>}
                    </>
                }
            />

            <Tabs items={tabs}/>

            <Outlet/>

            <Modal
                title="New profile"
                isOpen={creating}
                content={
                    <Field label="Profile name" hint="Lowercase letters, digits and hyphens." error={error}>
                        <input className="form-control" value={form.name}
                               onChange={event => setForm({...form, name: event.target.value})}/>
                    </Field>
                }
                actions={<>
                    <Button size="sm" className="mr-2" onClick={() => setCreating(false)}>Cancel</Button>
                    <Button size="sm" type="success" isLoading={busy}
                            isDisabled={!form.name.trim()} onClick={doCreate}>Create</Button>
                </>}
            />

            <Modal
                title="Import a world"
                isOpen={importing}
                content={
                    <>
                        <Field label="Profile name" hint="The imported world becomes this profile." error={error}>
                            <input className="form-control" value={form.name}
                                   onChange={event => setForm({...form, name: event.target.value})}/>
                        </Field>
                        <Field label="Save file" hint="A .zip world; it is kept as original_save.zip.">
                            <input className="form-control" type="file" accept=".zip"
                                   onChange={event => setForm({...form, file: event.target.files?.[0] || null})}/>
                        </Field>
                        {busy && <p className="hint">Uploading and converting… {progress}%</p>}
                        <p className="hint">The fleet must be stopped; conversion uses the manager's own Factorio.</p>
                    </>
                }
                actions={<>
                    <Button size="sm" className="mr-2" onClick={() => setImporting(false)}>Cancel</Button>
                    <Button size="sm" type="success" isLoading={busy}
                            isDisabled={!form.name.trim() || !form.file} onClick={doImport}>Import</Button>
                </>}
            />

            <ConfirmDialog
                title="Switch profile?"
                content={<p>
                    The current world is saved and stopped first, then {current} becomes active.
                    A failed save cancels the switch.
                </p>}
                isOpen={confirmSwitch}
                close={() => setConfirmSwitch(false)}
                onSuccess={doSwitch}
                confirmLabel="Save and switch"
            />

            <ConfirmDialog
                title="Delete this profile?"
                content={<p>Delete {deleting}? Its mods, settings and saves are removed with it.</p>}
                isOpen={deleting !== null}
                close={() => setDeleting(null)}
                onSuccess={doDelete}
                confirmLabel="Delete"
            />
        </Page>
    );
};

export default ProfileLayout;
