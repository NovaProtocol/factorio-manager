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
            <div className="lg:flex mb-6">
                <Panel
                    title="Convert save"
                    className="w-full"
                    content={
                        <>
                            <p className="mb-4">
                                One world in, the fleet's version out. The save is placed on
                                every server in turn, cut down to the surface that server
                                keeps -- its planet, or the space server's platforms -- saved,
                                stopped and taken back, and the six come out as
                                <span className="text-dirty-white"> &lt;name&gt;_converted.zip</span>.
                                One server at a time on purpose: each one loads the whole
                                world to cut it down, and six at once is six copies of it in
                                memory.
                            </p>
                            {(board || []).some(server => server.running)
                                ? <p className="text-red-light">
                                    Stop the servers before converting a save. A conversion
                                    changes a world, and a world cannot be changed while
                                    anybody could be connected to it.
                                </p>
                                : <UploadSaveForm onSuccess={updateList}/>}
                        </>
                    }
                />
            </div>

            {conversion && conversion.running &&
                <Panel
                    className="mb-4"
                    title="Converting"
                    content={
                        <p>
                            <span className="text-orange">{conversion.server || "starting"}</span>
                            {conversion.total ? ` — server ${conversion.index || 1} of ${conversion.total}` : ""}
                            . One server at a time; the next starts when this one has finished.
                            {(conversion.done || []).length > 0 &&
                                <span className="text-gray-light"> done: {(conversion.done || []).join(", ")}</span>}
                        </p>
                    }
                />}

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
                            {sortedSaves.map(save => {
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
        </>
    )
}

export default Saves;
