import React from "react";

// Which server the pages below are about.
//
// Every page in this interface is about one of the fleet's servers, so the choice
// sits at the top of the sidebar rather than inside any page: changing server should
// change what you are looking at, not which page you are on.

const state = status => {
    if (!status) return {text: "Unknown", color: "bg-gray-light"};
    if (!status.reachable) return {text: "Unreachable", color: "bg-red"};
    if (!status.running) return {text: "Stopped", color: "bg-red"};
    return {text: "Running", color: "bg-green"};
};

const NodePicker = ({fleet, selected, onSelect}) => {
    const current = fleet?.find(server => server.id === selected);
    const status = state(current);

    return (
        <div className="py-4 px-2 accentuated">
            <h1 className="text-dirty-white text-lg mb-2 mx-4">Server</h1>
            <div className="mx-4 mb-2">
                <select
                    className="shadow appearance-none border w-full py-2 px-3 text-black"
                    value={selected || ""}
                    onChange={event => onSelect(event.target.value)}
                >
                    {(!fleet || fleet.length === 0) && <option value="">Loading…</option>}
                    {fleet?.map(server => (
                        <option value={server.id} key={server.id}>{server.name}</option>
                    ))}
                </select>
            </div>
            <div className="mx-4 text-center">
                <div className={`${status.color} accentuated rounded px-2 py-1 text-black`}>{status.text}</div>
            </div>
            {current && !current.identified && current.running &&
                <p className="text-gray-light text-xs mx-4 mt-2">
                    Its mod has not answered yet, so it routes nobody.
                </p>
            }
        </div>
    );
};

export default NodePicker;
