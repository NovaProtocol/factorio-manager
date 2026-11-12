import React, {useState} from "react";
import {Outlet, useNavigate, useParams} from "react-router-dom";
import Page from "../../components/Page";
import Panel from "../../components/Panel";
import Button from "../../components/Button";
import ConfirmDialog from "../../components/ConfirmDialog";
import Tabs from "../../components/Tabs";
import StatusBadge from "../../components/StatusBadge";
import {useAuth} from "../../context/AuthContext";
import {useFleet} from "../../context/FleetContext";
import {useProfile} from "../../context/ProfileContext";

const ProfileLayout = () => {
    const {name} = useParams();
    const {profiles, active, activate} = useProfile();
    const {user} = useAuth();
    const fleet = useFleet();
    const navigate = useNavigate();
    const [confirm, setConfirm] = useState(false);
    const [busy, setBusy] = useState(false);
    const [error, setError] = useState(null);
    const isAdmin = user?.role === "admin";

    const profile = profiles.find(item => item.name === name);
    if (!profile) {
        return (
            <Page title="Profile not found" description={`No profile called ${name} exists.`}>
                <Button onClick={() => navigate("/profile")}>Back to profiles</Button>
            </Page>
        );
    }

    if (active?.name !== name) {
        const open = async () => {
            setBusy(true);
            setError(null);
            try {
                await activate(name);
                await fleet.refresh();
                setConfirm(false);
            } catch (err) {
                setError(err?.response?.data || "Could not open the profile.");
            } finally {
                setBusy(false);
            }
        };
        return (
            <Page title={name} description="This profile is not active.">
                <Panel
                    title="Not active"
                    content={
                        <>
                            <div className="flex items-center gap-3">
                                <StatusBadge tone="stopped">Inactive</StatusBadge>
                                <p className="text-gray-light">
                                    Open this profile to make it the active world. While the fleet is
                                    running, the current world is saved and stopped first.
                                </p>
                            </div>
                            {error && <p className="mt-3 text-red-light">{error}</p>}
                            <div className="mt-4">
                                <Button type="success" isLoading={busy} isDisabled={!isAdmin}
                                        onClick={() => fleet.anyRunning ? setConfirm(true) : open()}>
                                    Open profile
                                </Button>
                            </div>
                        </>
                    }
                />
                <ConfirmDialog
                    title="Save and switch profile?"
                    content={<p>
                        The current world is saved and stopped before {name} becomes active.
                    </p>}
                    isOpen={confirm}
                    close={() => setConfirm(false)}
                    onSuccess={open}
                    confirmLabel="Save and switch"
                />
            </Page>
        );
    }

    const single = profile.type === "single";
    const tabs = [
        {label: "Status", to: `/profile/${name}/status`},
        {label: "Mods", to: `/profile/${name}/mods`},
        {label: "Server settings", to: `/profile/${name}/settings`},
        {label: "Game settings", to: `/profile/${name}/game-settings`},
        ...(single ? [] : [{label: "Autosaves", to: `/profile/${name}/autosaves`}]),
        ...(!single && isAdmin ? [{label: "Ledger", to: `/profile/${name}/ledger`}] : []),
        {label: "Advanced", to: `/profile/${name}/advanced`},
        ...(isAdmin ? [{label: "Debug", to: `/profile/${name}/debug`}] : []),
    ];

    return (
        <Page title={name}
              description={single
                  ? "One ordinary Factorio world. No fleet conversion or runtime pages; the connector runs in solo mode for telemetry and speed control."
                  : "The mods, settings, saves and runtime state of this profile."}>
            <Tabs items={tabs}/>
            <Outlet/>
        </Page>
    );
};

export default ProfileLayout;
