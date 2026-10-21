import React, {useEffect, useMemo, useState} from "react";
import savesResource from "../../../api/resources/saves";
import Panel from "../../components/Panel";
import Button from "../../components/Button";
import UploadSaveForm from "./components/UploadSaveForm";
import {FontAwesomeIcon} from "@fortawesome/react-fontawesome";
import {faBroom, faClipboardCheck, faDownload, faSort, faSortDown, faSortUp, faTrashAlt} from "@fortawesome/free-solid-svg-icons";

// Module scope, like every other component: declared inside Saves it would be a
// new type on each render of the page.
const SortHeader = ({column, sort, onSort, children}) => {
    const active = sort.column === column;
    const icon = !active ? faSort : (sort.ascending ? faSortUp : faSortDown);

    return (
        <th className={`pr-4 cursor-pointer select-none hover:text-orange ${active ? 'text-orange' : ''}`}
            onClick={() => onSort(column)}
            aria-sort={active ? (sort.ascending ? 'ascending' : 'descending') : 'none'}>
            {children}
            <FontAwesomeIcon className="ml-2 text-gray-light" icon={icon}/>
        </th>
    );
};

const Saves = ({serverStatus, board, isAdmin}) => {

    // A save is the world this manager hosts. An external instance is not in it and never
    // will be, so it is not a row here and does not block a conversion.
    const hosted = (board || []).filter(server => !server.external);

    const [saves, setSaves] = useState([]);
    const [sort, setSort] = useState({column: null, ascending: true});
    const [saveName, setSaveName] = useState("");
    const [conversion, setConversion] = useState(null);
    const [selected, setSelected] = useState(null);
    const [detail, setDetail] = useState(null);
    const [cancelling, setCancelling] = useState(false);
    const [measuring, setMeasuring] = useState(false);
    const [applyingSettings, setApplyingSettings] = useState(false);

    // A save being converted has no archive yet. Asking for it is what produced
    // "no save called ... no such file or directory" on a click.
    // A conversion produces a save that does not exist yet, so the list shows one while it
    // runs. A re-measurement works on a save that is already there and must not invent one:
    // it used to list "x_converted_converted.zip" while it ran.
    const convertingSave = conversion && conversion.save
        ? (conversion.kind && conversion.kind !== "convert"
            ? conversion.save
            : conversion.save + "_converted")
        : null;

    // Re-measuring and cleaning both work on a save that already exists; only a conversion
    // produces one that does not exist yet.
    const runningLabel = conversion && conversion.kind === "measure"
        ? "Measuring"
        : conversion && conversion.kind === "clean" ? "Cleaning" : "Converting";

    const converting = conversion && conversion.running && convertingSave
        && selected === convertingSave;

    const size = bytes => (bytes || 0) > (1 << 20)
        ? `${((bytes || 0) / (1 << 20)).toFixed(1)} MB`
        : `${Math.round((bytes || 0) / 1024)} KB`;
    const [taking, setTaking] = useState(false);

    // Saving the world is asking all six servers to write their save and putting the six
    // into one archive, so what is in it is one moment rather than six an interval apart.
    const takeNow = async () => {
        setTaking(true);
        try {
            await savesResource.take(saveName);
            setSaveName("");
            updateList();
        } finally {
            setTaking(false);
        }
    };

    const updateList = () => {
        savesResource.list()
            .then(res => {
                if (res) {
                    setSaves(res);
                }
            })

    }

    useEffect(() => {
        updateList();
    }, []);

    // Six servers, one after another, so this is asked about separately from the upload: an
    // upload bar finishing says nothing about whether a world was cut down.
    // Clicking a save shows what it holds: one file per server, and how big each one is.
    useEffect(() => {
        if (converting) {
            // Its planets come from the conversion itself: which is being converted, which
            // are done and how big theirs came out, and which have not started.
            setDetail({
                name: selected,
                size: null,
                facts: null,
                entries: hosted.map(server => ({
                    server: server.id,
                    size: (conversion.sizes || {})[server.id] || 0,
                    state: conversion.server === server.id ? "converting"
                        : (conversion.done || []).includes(server.id) ? "done" : "waiting",
                })),
            });
            return;
        }

        if (!selected) {
            setDetail(null);
            return;
        }

        let live = true;
        savesResource.detail(selected).then(d => live && setDetail(d)).catch(() => live && setDetail(null));
        return () => { live = false; };
    }, [selected, converting, board, conversion]);

    useEffect(() => {
        let timer;
        const poll = async () => {
            try {
                setConversion(await savesResource.convertStatus());
            } catch (error) {
                setConversion(null);
            }
            timer = setTimeout(poll, 3000);
        };
        poll();
        return () => timer && clearTimeout(timer);
    }, []);

    // A header sorts by its column, and clicking it again reverses the order.
    // Size and date start with the biggest and newest first, because that is what
    // someone clicking them is looking for; a name starts at A.
    const clickSort = column => {
        setSort(current => {
            if (current.column === column) {
                return {column, ascending: !current.ascending};
            }
            return {column, ascending: column === 'name'};
        });
    };

    const sortedSaves = useMemo(() => {
        if (!sort.column) {
            return saves;
        }

        const value = save => {
            if (sort.column === 'size') {
                return save.size ?? 0;
            }
            if (sort.column === 'created_at') {
                return new Date(save.created_at ?? 0).getTime();
            }
            return String(save.name ?? '');
        };

        return [...saves].sort((a, b) => {
            const left = value(a);
            const right = value(b);
            const order = typeof left === 'string' ? left.localeCompare(right) : left - right;
            return sort.ascending ? order : -order;
        });
    }, [saves, sort]);

    // Re-measures an archive that already exists: loads each world on its own at 1x and
    // writes back what it costs. The worlds are not touched, only metadata.json is rebuilt.
    const rerunMeasurements = async (save) => {
        setMeasuring(true);
        try {
            await savesResource.measure(save.name);
            updateList();
            setDetail(await savesResource.detail(save.name));
        } finally {
            setMeasuring(false);
        }
    };

    // Cleans an archive that has already been converted: strips anything that is not each
    // server's own planet, platforms included, without rebuilding from the original world.
    const cleanSave = async (save) => {
        setMeasuring(true);
        try {
            await savesResource.clean(save.name);
            updateList();
            setDetail(await savesResource.detail(save.name));
        } finally {
            setMeasuring(false);
        }
    };

    const deleteSave = async (save) => {
        const res = await savesResource.remove(save.name);
        if (res) {
            updateList()
        }
    }

    // Restore the structure the archive was written with: the custom instances and their
    // surfaces, the build, and the settings files. Loading it afterwards has somewhere to
    // put every entry.
    const applySaveSettings = async () => {
        if (!selected) {
            return;
        }
        setApplyingSettings(true);
        try {
            const answer = await savesResource.applySettings(selected);
            const count = Object.keys(answer.servers || {}).length;
            window.flash(`Restored ${count} setting${count === 1 ? "" : "s"} from ${selected}.`, "green");
            setDetail(await savesResource.detail(selected));
        } catch (error) {
            window.flash(error?.response?.data || "Could not use this save's settings.", "red");
        } finally {
            setApplyingSettings(false);
        }
    }

    return (
        <>
            
                <Panel
                    title="Convert save"
                content={
                        conversion && conversion.running
                            ? <>
                                <p className="mb-4 text-gray-light">
                                    A conversion is running. The drop zone comes back when it
                                    has finished with all six servers.
                                </p>
                                {conversion.steps && conversion.steps.length > 0 &&
                                    <pre className="mb-4 max-h-64 overflow-y-auto text-xs text-gray-light whitespace-pre-wrap">
                                        {conversion.steps.slice(-40).join("\n")}
                                    </pre>}
                                <Button type="danger"
                                        isLoading={cancelling}
                                        onClick={async () => {
                                            setCancelling(true);
                                            try {
                                                await savesResource.cancelConvert();
                                            } finally {
                                                setCancelling(false);
                                            }
                                        }}>
                                    Cancel the conversion
                                </Button>
                            </>
                            : hosted.some(server => server.running)
                                ? <p className="text-red-light">
                                    Stop the servers before converting a save.
                                </p>
                                : <UploadSaveForm onSuccess={updateList}/>
                    }
                />
            <Panel
                className="mb-4"
                title="Saves"
                actions={<div className="flex items-center gap-2">
                    <input
                        className="shadow appearance-none border py-1 px-2 text-black"
                        placeholder="name (optional)"
                        value={saveName}
                        onChange={event => setSaveName(event.target.value)}
                    />
                    <Button isLoading={taking} onClick={takeNow}>Save the world now</Button>
                </div>}
                content={
                    <div className="overflow-x-auto w-full">
                        <table className="w-full">
                            <thead>
                            <tr className="text-left py-1">
                                <SortHeader column="name" sort={sort} onSort={clickSort}>Name</SortHeader>
                                <SortHeader column="created_at" sort={sort} onSort={clickSort}>Taken</SortHeader>
                                <SortHeader column="size" sort={sort} onSort={clickSort}>Size</SortHeader>
                                <th>Actions</th>
                            </tr>
                            </thead>
                            <tbody>
                        {conversion && conversion.running && conversion.save &&
                            <tr className="cursor-pointer hover:text-orange"
                                onClick={() => setSelected(conversion.save + "_converted")}>
                                <td className="pr-4 py-1 text-orange">
                                    {conversion.save + "_converted.zip (Converting)"}
                                </td>
                                <td className="pr-4 py-1 text-gray-light">
                                    {conversion.server ? `on ${conversion.server}` : "starting"}
                                </td>
                                <td className="pr-4 py-1 text-gray-light">—</td>
                                <td className="py-1"/>
                            </tr>}
                            {sortedSaves.map(save => {
                                return (
                                    <tr className={`py-2 md:py-1 cursor-pointer hover:text-orange ${selected === save.name ? "text-orange" : ""}`}
                                        key={save.name}
                                        onClick={() => setSelected(save.name)}>
                                        <td className="pr-4">
                                            <div>{save.name}</div>
                                        </td>
                                        <td className="pr-4">{(new Date(save.created_at || save.last_mod)).toLocaleString()}</td>
                                        <td className="pr-4">{parseFloat(save.size / 1024 / 1024).toFixed(3)} MB</td>
                                        <td>
                                            <a href={savesResource.downloadURL(save.name)} className="mr-2">
                                                <FontAwesomeIcon
                                                    className="text-gray-light cursor-pointer hover:text-orange"
                                                    icon={faDownload}/>
                                            </a>
                                            <FontAwesomeIcon className="text-gray-light cursor-pointer hover:text-orange mr-2"
                                                             title="Audit this save: re-measure RAM and UPS, and check every surface"
                                                             onClick={event => {
                                                                 event.stopPropagation();
                                                                 rerunMeasurements(save);
                                                             }}
                                                             icon={faClipboardCheck}/>
                                            <FontAwesomeIcon className="text-gray-light cursor-pointer hover:text-orange mr-2"
                                                             title="Clean this save: strip anything that is not its own planet"
                                                             onClick={event => {
                                                                 event.stopPropagation();
                                                                 cleanSave(save);
                                                             }}
                                                             icon={faBroom}/>
                                            <FontAwesomeIcon className="text-red cursor-pointer hover:text-red-light mr-2"
                                                             onClick={event => {
                                                                 event.stopPropagation();
                                                                 deleteSave(save);
                                                             }} icon={faTrashAlt}/>
                                        </td>
                                    </tr>
                                );
                            })}
                            </tbody>
                        </table>
                    </div>
                }
            />

            <Panel
                className="mb-4"
                title={converting
                    ? `${selected} — converting now${conversion.total ? `, server ${conversion.index || 1} of ${conversion.total}` : ""}`
                    : selected ? `${selected} — what it holds` : "Save details"}
                content={
                    !selected
                        ? <p className="text-gray-light">Click a save above to see what it holds.</p>
                        : !detail
                            ? <p className="text-gray-light">Reading {selected} …</p>
                            : <>
                                <p className="mb-4">
                                    <span className="text-dirty-white">{size(detail.size)}</span> in total
                                    {detail.facts && detail.facts.created_at &&
                                        ` · taken ${new Date(detail.facts.created_at).toLocaleString()}`}
                                    {detail.facts && detail.facts.mods && detail.facts.mods.length > 0 &&
                                        ` · mods: ${detail.facts.mods.map(mod => `${mod.name} ${mod.version}`).join(", ")}`}
                                </p>

                                {detail.conflicts && detail.conflicts.length > 0 &&
                                    <div className="mb-4 border border-orange p-3">
                                        <p className="text-orange font-bold mb-2">
                                            This save has settings the fleet no longer has:
                                        </p>
                                        <ul className="mb-2 text-sm">
                                            {detail.conflicts.map((conflict, index) => (
                                                <li key={index}>
                                                    {conflict.kind === "world"
                                                        ? `custom world “${conflict.name}” (${conflict.id})`
                                                        : conflict.kind === "mods"
                                                            ? "a different mod set (the save was made with other mods)"
                                                            : `custom surface “${conflict.surface}” on “${conflict.name}”`}
                                                </li>
                                            ))}
                                        </ul>
                                        <p className="mb-3 text-sm text-gray-light">
                                            Loading it with the current settings can leave a custom world or
                                            surface with nowhere to go, and a different mod set will refuse the
                                            world or desync it. Use this save's settings to bring them back first.
                                        </p>
                                        {isAdmin &&
                                            <Button size="sm" type="success" isLoading={applyingSettings}
                                                    onClick={applySaveSettings}>
                                                Use the settings on this save
                                            </Button>}
                                    </div>}

                                <p className="mb-4 text-gray-light">
                                    Loading this world is on Controls, with the fleet's other controls: an
                                    archive goes back to all six servers at once, never one at a time.
                                </p>

                                {detail.metadata && detail.metadata.total_expected_ram_mib > 0 &&
                                    <p className="mb-4 text-gray-light">
                                        expected when loaded: <span className="text-dirty-white">
                                            {Math.round(detail.metadata.total_expected_ram_mib)} MiB
                                        </span> across the fleet
                                        {detail.metadata.planets && Object.keys(detail.metadata.planets).sort().map(id => {
                                            const planet = detail.metadata.planets[id];
                                            return ` · ${id}: ${Math.round(planet.rss_mib || 0)} MiB${planet.ups ? `, ${Math.round(planet.ups)} UPS` : ""}`;
                                        })}
                                    </p>}

                                <table className="w-full">
                                    <thead>
                                    <tr className="text-left py-1 text-gray-light">
                                        <th className="pr-4">Server</th>
                                        <th className="pr-4">World</th>
                                        <th className="pr-4">Its save</th>
                                        <th className="pr-4">Size</th>
                                        <th className="pr-4">RAM</th>
                                        <th className="pr-4">UPS</th>
                                        <th className="pr-4">Share</th>
                                        <th>State</th>
                                    </tr>
                                    </thead>
                                    <tbody>
                                    {(detail.entries || []).map(entry => {
                                        const planet = detail.metadata && detail.metadata.planets
                                            && detail.metadata.planets[entry.server];

                                        return (
                                        <tr key={entry.server}>
                                            <td className="pr-4 py-1">{entry.server}</td>
                                            <td className="pr-4 py-1">
                                                {entry.world || "—"}
                                                {entry.kind && <span className="text-gray-light"> ({entry.kind})</span>}
                                                {entry.surfaces && entry.surfaces.length > 0 &&
                                                    <span className="text-gray-light"> · {entry.surfaces.join(", ")}</span>}
                                            </td>
                                            <td className="pr-4 py-1 text-gray-light">{entry.server}.zip</td>
                                            <td className="pr-4 py-1">{size(entry.size)}</td>
                                            <td className="pr-4 py-1">{planet ? `${Math.round(planet.rss_mib || 0)} MiB` : "—"}</td>
                                            <td className="pr-4 py-1 text-gray-light">{planet && planet.ups ? Math.round(planet.ups) : "—"}</td>
                                            <td className="pr-4 py-1 text-gray-light">
                                                {detail.size ? `${Math.round(100 * entry.size / detail.size)}%` : "—"}
                                            </td>
                                            <td className="py-1">
                                                {entry.state === "converting"
                                                    ? <span className="text-orange">converting</span>
                                                    : entry.state === "done"
                                                        ? <span className="text-green">done</span>
                                                        : entry.state === "waiting"
                                                            ? <span className="text-gray-light">waiting</span>
                                                            : <span className="text-gray-light">—</span>}
                                            </td>
                                        </tr>
                                        )})}
                                    {hosted
                                        .filter(server => !(detail.entries || []).some(entry => entry.server === server.id))
                                        .map(server => (
                                            <tr key={server.id}>
                                                <td className="pr-4 py-1">{server.id}</td>
                                                <td className="pr-4 py-1 text-gray-light">—</td>
                                                <td className="pr-4 py-1 text-gray-light">—</td>
                                                <td className="pr-4 py-1 text-gray-light">—</td>
                                                <td className="pr-4 py-1 text-gray-light">—</td>
                                                <td className="pr-4 py-1 text-gray-light">—</td>
                                                <td className="pr-4 py-1 text-gray-light">—</td>
                                                <td className="py-1 text-red-light">
                                                    {conversion && conversion.running && conversion.server === server.id
                                                        ? "converting" : "not in this save"}
                                                </td>
                                            </tr>
                                        ))}
                                    </tbody>
                                </table>
                            </>
                }
            />
        </>
    )
}

export default Saves;
