import React, {useEffect, useMemo, useState} from "react";
import savesResource from "../../../api/resources/saves";
import Panel from "../../components/Panel";
import Button from "../../components/Button";
import UploadSaveForm from "./components/UploadSaveForm";
import {FontAwesomeIcon} from "@fortawesome/react-fontawesome";
import {faDownload, faSort, faSortDown, faSortUp, faTrashAlt} from "@fortawesome/free-solid-svg-icons";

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

const Saves = ({serverStatus, board}) => {

    const [saves, setSaves] = useState([]);
    const [sort, setSort] = useState({column: null, ascending: true});
    const [saveName, setSaveName] = useState("");
    const [conversion, setConversion] = useState(null);
    const [selected, setSelected] = useState(null);
    const [detail, setDetail] = useState(null);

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
        if (!selected) {
            setDetail(null);
            return;
        }
        let live = true;
        savesResource.detail(selected).then(d => live && setDetail(d)).catch(() => live && setDetail(null));
        return () => { live = false; };
    }, [selected]);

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

    const deleteSave = async (save) => {
        const res = await savesResource.remove(save.name);
        if (res) {
            updateList()
        }
    }

    return (
        <>
            
                <Panel
                    title="Convert save"
                content={
                        conversion && conversion.running
                            ? <p className="text-gray-light">
                                A conversion is running. The drop zone comes back when it has
                                finished with all six servers.
                            </p>
                            : (board || []).some(server => server.running)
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
                                // A save being converted has no archive yet, so its planets come from the conversion
    // itself: which server is on, which are done and how big theirs came out, and which
    // have not started. Asking for the archive is what made this sit on "Reading ...".
    const converting = conversion && conversion.running && conversion.save
        && selected === conversion.save + "_converted";

    const stateOf = id => {
        if (!conversion) return "—";
        if (conversion.server === id) return <span className="text-orange">converting</span>;
        if ((conversion.done || []).includes(id)) return <span className="text-green">done</span>;
        return <span className="text-gray-light">waiting</span>;
    };

    return (
                                    <tr className="py-2 md:py-1" key={save.name}>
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
                                            <FontAwesomeIcon className="text-red cursor-pointer hover:text-red-light mr-2"
                                                             onClick={() => deleteSave(save)} icon={faTrashAlt}/>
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
                title={selected ? `${selected} — what it holds` : "Save details"}
                content={
                    converting
                        ? <>
                            <p className="mb-4">
                                Being converted right now
                                {conversion.total ? ` — server ${conversion.index || 1} of ${conversion.total}` : ""}.
                                Each server loads the whole world, keeps its own planet and
                                hands the result back.
                            </p>
                            <table className="w-full text-left">
                                <thead>
                                <tr className="text-gray-light">
                                    <th className="pr-4">Server</th>
                                    <th className="pr-4">Its save</th>
                                    <th className="pr-4">Size</th>
                                    <th>State</th>
                                </tr>
                                </thead>
                                <tbody>
                                {(board || []).map(server => (
                                    <tr key={server.id}>
                                        <td className="pr-4 py-1">{server.id}</td>
                                        <td className="pr-4 py-1 text-gray-light">{server.id}.zip</td>
                                        <td className="pr-4 py-1">
                                            {(conversion.sizes || {})[server.id]
                                                ? size(conversion.sizes[server.id])
                                                : <span className="text-gray-light">—</span>}
                                        </td>
                                        <td className="py-1">{stateOf(server.id)}</td>
                                    </tr>
                                ))}
                                </tbody>
                            </table>
                          </>
                    converting
                        ? <>
                            <p className="mb-4">
                                Being converted right now
                                {conversion.total ? ` — server ${conversion.index || 1} of ${conversion.total}` : ""}.
                                Each server loads the whole world, keeps its own planet, and
                                hands the result back.
                            </p>
                            <table className="w-full text-left">
                                <thead>
                                <tr className="text-gray-light">
                                    <th className="pr-4">Server</th>
                                    <th className="pr-4">Its save</th>
                                    <th className="pr-4">Size</th>
                                    <th>State</th>
                                </tr>
                                </thead>
                                <tbody>
                                {(board || []).map(server => (
                                    <tr key={server.id}>
                                        <td className="pr-4 py-1">{server.id}</td>
                                        <td className="pr-4 py-1 text-gray-light">{server.id}.zip</td>
                                        <td className="pr-4 py-1">
                                            {(conversion.sizes || {})[server.id]
                                                ? size(conversion.sizes[server.id])
                                                : <span className="text-gray-light">—</span>}
                                        </td>
                                        <td className="py-1">{stateOf(server.id)}</td>
                                    </tr>
                                ))}
                                </tbody>
                            </table>
                          </>
                        : !selected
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

                                <table className="w-full text-left">
                                    <thead>
                                    <tr className="text-gray-light">
                                        <th className="pr-4">Server</th>
                                        <th className="pr-4">Its save</th>
                                        <th className="pr-4">Size</th>
                                        <th className="pr-4">Share</th>
                                        <th>State</th>
                                    </tr>
                                    </thead>
                                    <tbody>
                                    {(detail.entries || []).map(entry => (
                                        <tr key={entry.server}>
                                            <td className="pr-4 py-1">{entry.server}</td>
                                            <td className="pr-4 py-1 text-gray-light">{entry.server}.zip</td>
                                            <td className="pr-4 py-1">{size(entry.size)}</td>
                                            <td className="pr-4 py-1 text-gray-light">
                                                {detail.size ? `${Math.round(100 * entry.size / detail.size)}%` : "—"}
                                            </td>
                                            <td className="py-1">
                                                {conversion && conversion.running && conversion.server === entry.server
                                                    ? <span className="text-orange">converting</span>
                                                    : <span className="text-gray-light">—</span>}
                                            </td>
                                        </tr>
                                    ))}
                                    {(board || [])
                                        .filter(server => !(detail.entries || []).some(entry => entry.server === server.id))
                                        .map(server => (
                                            <tr key={server.id}>
                                                <td className="pr-4 py-1">{server.id}</td>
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
