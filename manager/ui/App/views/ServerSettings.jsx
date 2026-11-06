import Panel from "../components/Panel";
import React, {useEffect, useState} from "react";
import settingsResource from "../../api/resources/settings";
import Button from "../components/Button";
import {CheckboxField, Dropdown, NumberField, SettingGroup, SettingRow, TextField} from "../components/SettingsControls";
import {useProfile} from "../context/ProfileContext";

// The same shape as the game settings page: a label, one control, and the game's
// own explanation behind a question mark. Booleans are checkboxes, numbers take
// numbers only, and a field still holding the value the game ships is marked
// "(default)".
const prettify = key => key.replaceAll('_', ' ');

// Grouped the way the server settings read, so related options sit together.
// Anything the game adds that is not listed here lands in "Other" rather than
// disappearing from the page.
const CATEGORIES = [
    {
        title: 'General',
        keys: ['name', 'description', 'tags', 'visibility', 'max_players',
               'ignore_player_limit_for_returning_players', 'require_user_verification'],
    },
    {
        title: 'Gameplay',
        keys: ['allow_commands', 'admins', 'auto_pause', 'auto_pause_when_players_connect',
               'only_admins_can_pause_the_game', 'afk_autokick_interval'],
    },
    {
        title: 'Autosave',
        keys: ['autosave_interval', 'autosave_slots', 'autosave_only_on_server', 'non_blocking_saving'],
    },
    {
        title: 'Networking',
        keys: ['max_upload_in_kilobytes_per_second', 'max_upload_slots',
               'minimum_latency_in_ticks', 'max_heartbeats_per_second'],
    },
    {
        title: 'Map streaming',
        keys: ['maximum_segment_size', 'maximum_segment_size_peer_count',
               'minimum_segment_size', 'minimum_segment_size_peer_count'],
    },
    {
        title: 'Authentication',
        keys: ['username', 'password', 'token', 'game_password'],
    },
];

// A fleet owns autosave, auto-pause and the pause permission itself: six independent game
// timers are six moments of one world, and pausing can stall the connector. A solo world is
// ordinary Factorio, so those fields stay on the page and remain the owner's to change.
const FLEET_HIDDEN_KEYS = new Set([
    'name', 'description',
    'auto_pause', 'auto_pause_when_players_connect',
    'autosave_interval', 'autosave_slots', 'autosave_only_on_server', 'non_blocking_saving',
]);

const ALLOW_COMMANDS = [
    {value: 'true', label: 'Everyone'},
    {value: 'admins-only', label: 'Admins only'},
    {value: 'false', label: 'Nobody'},
];

const ServerSettings = () => {
    const {active} = useProfile();
    const single = active?.type === "single";
    const hiddenKeys = single ? new Set() : FLEET_HIDDEN_KEYS;

    const [settings, setSettings] = useState();
    const [defaults, setDefaults] = useState({});
    const [edits, setEdits] = useState({});
    const [isSaving, setIsSaving] = useState(false);
    const [loadError, setLoadError] = useState(null);

    const load = () => settingsResource.server.list()
        .then(next => {
            setSettings(next);
            setLoadError(null);
        })
        .catch(err => {
            setSettings({});
            setLoadError(err.response?.data?.error || (single
                ? "Could not read this profile's settings."
                : "Could not read the fleet's settings."));
        });

    useEffect(() => {
        load();
        settingsResource.server.defaults()
            .then(setDefaults)
            .catch(() => setDefaults({}));
    }, []);

    const current = key => (edits[key] !== undefined ? edits[key] : settings[key]);
    const setValue = (key, value) => setEdits(all => ({...all, [key]: value}));

    const noteFor = key =>
        defaults[key] !== undefined && String(defaults[key]) === String(current(key)) ? '(default)' : null;

    const save = async () => {
        setIsSaving(true);

        const payload = {...settings};
        Object.keys(edits).forEach(key => {
            payload[key] = typeof settings[key] === 'number' ? Number(edits[key]) : edits[key];
        });

        try {
            await settingsResource.server.update(payload);
            await load();
            setEdits({});
            window.flash('Server settings saved.', 'green');
        } finally {
            setIsSaving(false);
        }
    };

    const rows = [];

    if (settings) {
        Object.keys(settings).forEach(key => {
            if (key.startsWith('_comment_') || hiddenKeys.has(key)) {
                return;
            }

            const value = current(key);
            const comment = settings['_comment_' + key];
            const description = Array.isArray(comment) ? comment.join(' ') : comment;

            if (key === 'allow_commands') {
                rows.push(
                    <SettingRow key={key} label={prettify(key)} note={noteFor(key)} description={description}>
                        <Dropdown value={String(value)} options={ALLOW_COMMANDS}
                                  onChange={next => setValue(key, next)}/>
                    </SettingRow>
                );
                return;
            }

            // The fleet decides who may pause; showing it enabled would suggest the page can
            // turn the rule off. A solo world has no other server to protect, so it stays a
            // normal checkbox.
            if (!single && key === 'only_admins_can_pause_the_game') {
                rows.push(
                    <SettingRow key={key} label={prettify(key)} note="enforced by the fleet" description={description}>
                        <CheckboxField checked={true} disabled={true} onChange={() => undefined}/>
                    </SettingRow>
                );
                return;
            }

            if (key === 'visibility' && value && typeof value === 'object') {
                rows.push(
                    <SettingRow key={key} label={prettify(key)} description={description}>
                        <div className="flex flex-wrap items-center">
                            {Object.keys(value).map(scope => (
                                <label key={scope} className="mr-4 flex items-center">
                                    <CheckboxField checked={Boolean(value[scope])}
                                                   onChange={checked => setValue('visibility', {...value, [scope]: checked})}/>
                                    <span className="ml-2">{scope}</span>
                                </label>
                            ))}
                        </div>
                    </SettingRow>
                );
                return;
            }

            if (Array.isArray(value)) {
                rows.push(
                    <SettingRow key={key} label={prettify(key)} note={noteFor(key)} description={description}>
                        <TextField value={value.join(', ')}
                                   onChange={next => setValue(key, next.split(',').map(part => part.trim()).filter(Boolean))}/>
                    </SettingRow>
                );
                return;
            }

            let control;
            if (typeof value === 'boolean') {
                control = <CheckboxField checked={Boolean(value)}
                                        onChange={checked => setValue(key, checked)}/>;
            } else if (typeof value === 'number') {
                control = <NumberField value={String(value)}
                                       onChange={next => setValue(key, next)}/>;
            } else {
                control = <TextField value={value === null || value === undefined ? '' : String(value)}
                                     onChange={next => setValue(key, next)}/>;
            }

            rows.push(
                <SettingRow key={key} label={prettify(key)} note={noteFor(key)} description={description}>
                    {control}
                </SettingRow>
            );
        });
    }

    const grouped = new Map(CATEGORIES.map(category => [category.title, []]));
    grouped.set('Other', []);

    rows.forEach(row => {
        const category = CATEGORIES.find(entry => entry.keys.includes(row.key));
        grouped.get(category ? category.title : 'Other').push(row);
    });

    const hasRows = rows.length > 0;
    const content = hasRows ? (
        <>
            {Array.from(grouped.entries())
                .filter(([, groupRows]) => groupRows.length)
                .map(([title, groupRows]) => (
                    <React.Fragment key={title}>
                        <SettingGroup title={title}/>
                        {groupRows}
                    </React.Fragment>
                ))}
        </>
    ) : (
        <p className="text-gray-light">
            {loadError || (settings
                ? (single
                    ? "This profile has no server-settings.json yet."
                    : "The fleet has no server-settings.json yet. Start a server once, or add the file to a node.")
                : (single ? "Loading the profile's settings…" : "Loading the fleet's settings…"))}
        </p>
    );

    return (
        <form className="mb-4" onSubmit={event => { event.preventDefault(); save(); }}>
            <Panel
                title="Server Settings"
                description={single
                    ? "All Factorio server settings for this world. Pause-on-join, autosave and pause permissions apply to this one server. Changes take effect when the world next starts."
                    : "Fleet settings. Autosave, auto-pause and pause permissions are managed by the manager."}
                content={content}
                actions={
                    <Button size="sm" type="success" isLoading={isSaving} isDisabled={!hasRows}
                            onClick={save}>Save</Button>
                }
            />
        </form>
    )
}

export default ServerSettings;
