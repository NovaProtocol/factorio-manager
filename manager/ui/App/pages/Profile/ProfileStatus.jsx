import React, {useEffect, useState} from "react";
import {useNavigate, useParams} from "react-router-dom";
import Panel from "../../components/Panel";
import DataTable from "../../components/DataTable";
import StatusBadge, {toneFor} from "../../components/StatusBadge";
import Button from "../../components/Button";
import {Loading} from "../../components/Feedback";
import controlResource from "../../../api/resources/control";
import profilesResource from "../../../api/resources/profiles";
import {useAuth} from "../../context/AuthContext";
import {useProfile} from "../../context/ProfileContext";

const size = bytes => {
    if (!bytes) return "n/a";
    if (bytes > 1 << 30) return `${(bytes / (1 << 30)).toFixed(1)} GB`;
    if (bytes > 1 << 20) return `${(bytes / (1 << 20)).toFixed(1)} MB`;
    return `${Math.round(bytes / 1024)} KB`;
};

const ProfileStatus = () => {
    const {name} = useParams();
    const navigate = useNavigate();
    const {user} = useAuth();
    const {convert} = useProfile();
    const [state, setState] = useState(null);
    const [profile, setProfile] = useState(null);
    const [error, setError] = useState(null);
    const [convertBusy, setConvertBusy] = useState(false);
    const [convertError, setConvertError] = useState(null);

    useEffect(() => {
        let timer = null;
        const load = async () => {
            try {
                const [status, summary] = await Promise.all([
                    controlResource.profileStatus(name),
                    profilesResource.list().then(list => list.find(item => item.name === name)),
                ]);
                setState(status);
                setProfile(summary);
                setError(null);
            } catch (err) {
                setError(err?.response?.data || "Could not read the profile status.");
            } finally {
                timer = setTimeout(load, 5000);
            }
        };
        load();
        return () => timer && clearTimeout(timer);
    }, [name]);

    if (!state && !error) {
        return <Panel title="Status" content={<Loading label="Reading the profile…"/>}/>;
    }
    if (error) {
        return <Panel title="Status" content={<p className="text-red-light">{error}</p>}/>;
    }

    const conversion = state.conversion;
    const rows = state.servers || [];
    const single = profile?.type === "single";
    const anyRunning = rows.some(server => server.running);
    const isAdmin = user?.role === "admin";

    const convertToMulti = async () => {
        setConvertBusy(true);
        setConvertError(null);
        try {
            const answer = await convert(name);
            navigate(`/profile/${answer.profile}/status`);
        } catch (err) {
            setConvertError(err?.response?.data || "The Solo profile could not be converted.");
        } finally {
            setConvertBusy(false);
        }
    };

    return (
        <>
            <Panel
                title="Profile"
                content={
                    <>
                        <div className="flex flex-wrap items-center gap-3 mb-4">
                            <StatusBadge tone={toneFor(state.status)}>
                                Status: {state.label || state.status}
                            </StatusBadge>
                            <span className="hint">{state.detail}</span>
                        </div>
                        <div className="grid gap-4 md:grid-cols-5">
                            <div>
                                <p className="text-sm text-gray-light">Type</p>
                                <p className="text-dirty-white">
                                    {profile?.type === "single" ? "Single Server" : "Multi Server"}
                                </p>
                            </div>
                            <div>
                                <p className="text-sm text-gray-light">Last played</p>
                                <p className="text-dirty-white">
                                    {profile?.last_played_at ? new Date(profile.last_played_at).toLocaleString() : "n/a"}
                                </p>
                            </div>
                            <div>
                                <p className="text-sm text-gray-light">Mods</p>
                                <p className="text-dirty-white">{profile?.mods ?? "n/a"}</p>
                            </div>
                            <div>
                                <p className="text-sm text-gray-light">Live saves</p>
                                <p className="text-dirty-white">{profile?.live_saves ?? "n/a"}</p>
                            </div>
                            <div>
                                <p className="text-sm text-gray-light">Size</p>
                                <p className="text-dirty-white">{size(profile?.size_bytes)}</p>
                            </div>
                        </div>
                    </>
                }
            />

            {single && (
                <Panel
                    title="Convert to Multi Server"
                    description="Creates a new Multi Server profile and leaves this Solo profile untouched."
                    content={
                        <>
                            <p className="hint">
                                The manager converts this world into a fleet, pre-creating every
                                planet surface. The new profile is named <span className="text-dirty-white">
                                    {name}_converted</span>, then <span className="text-dirty-white">
                                    {name}_converted1</span> if the first name already exists.
                            </p>
                            {anyRunning && (
                                <p className="hint mt-2 text-orange">
                                    Stop the Solo server before converting.
                                </p>
                            )}
                            {convertError && <p className="mt-3 text-red-light">{convertError}</p>}
                            <div className="mt-4">
                                <Button type="success" isLoading={convertBusy}
                                        isDisabled={!isAdmin || anyRunning || conversion?.running}
                                        onClick={convertToMulti}>
                                    Convert to Multi Server
                                </Button>
                            </div>
                        </>
                    }
                />
            )}

            {conversion?.running && (
                <Panel
                    title="Converting"
                    description="The manager is preparing this profile. The fleet cannot start until it finishes."
                    content={
                        <>
                            <p className="text-dirty-white">
                                {conversion.server || conversion.save || "preparing the world"}
                                {conversion.total ? ` · ${conversion.done?.length || 0}/${conversion.total}` : ""}
                            </p>
                            <div className="mt-3 h-2 bg-gray-dark">
                                <div className="h-2 bg-orange"
                                     style={{width: `${conversion.total ? ((conversion.index || 0) / conversion.total) * 100 : 15}%`}}/>
                            </div>
                            {conversion.steps?.length > 0 && (
                                <pre className="mt-3 max-h-64 overflow-y-auto text-xs text-gray-light whitespace-pre-wrap">
                                    {conversion.steps.slice(-20).join("\n")}
                                </pre>
                            )}
                        </>
                    }
                />
            )}

            <Panel
                title={single ? "Server" : "Servers"}
                description={single
                    ? "The one Factorio process for this world. Start it from Control."
                    : "State and memory for this profile. Servers are started only from Control."}
                flush={true}
                content={
                    <DataTable
                        size="large"
                        columns={[
                            {
                                key: "id", label: single ? "Instance" : "Server", className: "w-[14%]",
                                render: server => single ? "World" : server.id,
                            },
                            {
                                key: "state", label: "State", className: "w-[12%]", render: server => (
                                    <StatusBadge tone={toneFor(server.state)}>{server.state}</StatusBadge>
                                ),
                            },
                            {key: "expected", label: "Expected", className: "w-[12%]", render: server => server.expected || "n/a"},
                            {
                                key: "ram_mib", label: "RAM", align: "right", className: "w-[10%]",
                                render: server => server.ram_mib ? `${Math.round(server.ram_mib)} MiB` : "n/a",
                            },
                            {
                                key: "ups", label: "UPS", align: "right", className: "w-[8%]",
                                render: server => server.ups == null ? "n/a" : Math.round(server.ups),
                            },
                            {
                                key: "players", label: "Players", align: "right", className: "w-[10%]",
                                render: server => (server.players || []).length || "n/a",
                            },
                            {key: "tick", label: "Tick", align: "right", className: "w-[12%]", render: server => server.tick ?? "n/a"},
                            {key: "address", label: "Address", className: "w-[22%]", render: server => server.address || "n/a"},
                        ]}
                        rows={rows}
                        rowKey={server => server.id}
                        empty="No server has answered yet."
                    />
                }
            />
        </>
    );
};

export default ProfileStatus;
