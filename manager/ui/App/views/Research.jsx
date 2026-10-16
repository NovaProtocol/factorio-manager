import React, {useEffect, useState} from "react";
import Panel from "../components/Panel";
import ProgressBar from "../components/ProgressBar";
import nodes from "../../api/resources/nodes";

// The shared tech tree, and what each planet is contributing to it.
//
// One tree in Space Age, one copy per save after the split, so this is where the
// copies are added back up: the bar is the whole fleet's progress, and the rows
// under it are each server's own, which is what makes a planet that is not pulling
// its weight visible.
const Research = () => {
    const [state, setState] = useState(null);

    useEffect(() => {
        let timer;

        const refresh = async () => {
            try {
                setState(await nodes.research());
            } finally {
                timer = setTimeout(refresh, 5000);
            }
        };

        refresh();
        return () => clearTimeout(timer);
    }, []);

    const progress = Math.round((state?.progress || 0) * 100);

    return (
        <Panel
            title="Research"
            content={
                state
                    ? <>
                        <h2 className="text-lg text-dirty-white mb-2">
                            {state.current || "Nothing being researched across the fleet"}
                        </h2>
                        <ProgressBar
                            value={progress}
                            label="Fleet progress"
                            detail={`${progress}%`}
                            className="mb-4"
                        />
                        <table className="w-full text-left mb-4">
                            <thead>
                            <tr className="text-gray-light">
                                <th className="pr-4">Server</th>
                                <th className="pr-4">Its own bar</th>
                            </tr>
                            </thead>
                            <tbody>
                            {Object.entries(state.planets || {}).map(([id, value]) => (
                                <tr key={id}>
                                    <td className="pr-4 py-1">{id}</td>
                                    <td className="pr-4 py-1">{Math.round(value * 100)}%</td>
                                </tr>
                            ))}
                            {Object.keys(state.planets || {}).length === 0 &&
                                <tr><td colSpan={2} className="text-gray-light">No server is researching.</td></tr>}
                            </tbody>
                        </table>
                        <p className="text-gray-light text-sm">
                            {state.researched?.length || 0} technologies researched across the fleet
                        </p>
                        {state.current &&
                            <p className="text-gray-light text-sm mt-2">
                                Every contribution is added to this one bar, so two planets working on the same
                                technology both count.
                            </p>}
                    </>
                    : <p className="text-gray-light">Loading…</p>
            }
        />
    );
};

export default Research;
