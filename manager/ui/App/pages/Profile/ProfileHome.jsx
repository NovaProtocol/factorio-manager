import React, {useEffect, useState} from "react";
import {useNavigate} from "react-router-dom";
import Page from "../../components/Page";
import Panel from "../../components/Panel";
import Button from "../../components/Button";
import DataTable from "../../components/DataTable";
import StatusBadge from "../../components/StatusBadge";
import NewProfileModal from "../../components/NewProfileModal";
import DeleteProfileModal from "../../components/DeleteProfileModal";
import RenameProfileModal from "../../components/RenameProfileModal";
import {useProfile} from "../../context/ProfileContext";
import {useAuth} from "../../context/AuthContext";

const size = bytes => {
    if (!bytes) return "n/a";
    if (bytes > 1 << 30) return `${(bytes / (1 << 30)).toFixed(1)} GB`;
    if (bytes > 1 << 20) return `${(bytes / (1 << 20)).toFixed(1)} MB`;
    return `${Math.round(bytes / 1024)} KB`;
};

const when = value => value ? new Date(value).toLocaleString() : "Never";
const typeLabel = type => type === "single" ? "Single Server" : "Multi Server";

const ProfileHome = () => {
    const {profiles, refresh} = useProfile();
    const {user} = useAuth();
    const isAdmin = user?.role === "admin";
    const navigate = useNavigate();
    const [creating, setCreating] = useState(false);
    const [deleting, setDeleting] = useState(null);
    const [renaming, setRenaming] = useState(null);

    useEffect(() => {
        refresh();
    }, [refresh]);

    return (
        <Page title="Profiles" description="Worlds managed by this manager. Open one to play or manage it.">
            <Panel
                title="All profiles"
                description="Each profile is a complete world. Multi Server splits it into a fleet; Single Server runs one ordinary Factorio instance."
                flush={true}
                actions={isAdmin && <Button size="sm" type="success" onClick={() => setCreating(true)}>New profile</Button>}
                content={
                    <DataTable
                        size="large"
                        columns={[
                            {
                                key: "name", label: "Profile", className: "w-[15%]", render: profile => (
                                    <span className={profile.active ? "text-orange" : "text-dirty-white"}>
                                        {profile.name}
                                    </span>
                                ),
                            },
                            {
                                key: "type", label: "Type", className: "w-[16%]", render: profile => (
                                    <span className="text-gray-light">{typeLabel(profile.type)}</span>
                                ),
                            },
                            {
                                key: "active", label: "State", className: "w-[10%]", render: profile => (
                                    <StatusBadge tone={profile.active ? "working" : "stopped"}>
                                        {profile.active ? "Active" : "Inactive"}
                                    </StatusBadge>
                                ),
                            },
                            {key: "last_played_at", label: "Last played", className: "w-[16%]", render: profile => when(profile.last_played_at)},
                            {key: "mods", label: "Mods", align: "right", className: "w-[8%]"},
                            {key: "size_bytes", label: "Size", align: "right", className: "w-[7%]", render: profile => size(profile.size_bytes)},
                            {
                                key: "actions", label: "", align: "right", className: "w-[28%]", render: profile => (
                                    <div className="flex flex-wrap justify-end gap-2">
                                        <button className="text-orange hover:text-dirty-white"
                                                onClick={() => navigate(`/profile/${profile.name}/status`)}>
                                            Open
                                        </button>
                                        {isAdmin && (
                                            <>
                                                <button className="text-gray-light hover:text-orange"
                                                        onClick={() => setRenaming(profile.name)}>
                                                    Rename
                                                </button>
                                                <button className="text-red hover:text-red-light"
                                                        onClick={() => setDeleting(profile.name)}>
                                                    Delete
                                                </button>
                                            </>
                                        )}
                                    </div>
                                ),
                            },
                        ]}
                        rows={profiles}
                        rowKey={profile => profile.name}
                        empty="No profiles yet. Import a save or make a new Solo world."
                    />
                }
            />

            <NewProfileModal isOpen={creating}
                             close={() => setCreating(false)}
                             onCreated={name => navigate(`/profile/${name}/status`)}/>
            <DeleteProfileModal profile={deleting}
                                close={() => setDeleting(null)}
                                onDeleted={() => {
                                    refresh();
                                    navigate("/profile");
                                }}/>
            <RenameProfileModal profile={renaming}
                                close={() => setRenaming(null)}
                                onRenamed={name => {
                                    refresh();
                                    navigate(`/profile/${name}/status`);
                                }}/>
        </Page>
    );
};

export default ProfileHome;
