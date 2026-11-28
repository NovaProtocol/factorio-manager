import React, {useEffect, useState} from "react";
import {useParams} from "react-router-dom";
import Panel from "../../components/Panel";
import DataTable from "../../components/DataTable";
import {Loading} from "../../components/Feedback";
import profileRuntime from "../../../api/resources/profileRuntime";

const Research = () => {
    const {name} = useParams();
    const [state, setState] = useState(null);
    const [error, setError] = useState(null);

    useEffect(() => {
        let timer = null;
        const load = async () => {
            try {
                setState(await profileRuntime.research(name));
                setError(null);
            } catch (err) {
                setError(err?.response?.data || "Could not read the research state.");
            } finally {
                timer = setTimeout(load, 5000);
            }
        };
        load();
        return () => timer && clearTimeout(timer);
    }, [name]);

    if (error) {
        return <Panel title="Research" content={<p className="text-red-light">{error}</p>}/>;
    }
    if (!state) {
        return <Panel title="Research" content={<Loading/>}/>;
    }

    const percent = Math.round((state.progress || 0) * 100);
    const levels = Object.entries(state.levels || {})
        .map(([tech, level]) => ({tech, level}))
        .sort((a, b) => b.level - a.level || a.tech.localeCompare(b.tech));

    return (
        <>
            <Panel title="Current research" content={
                <>
                    <p className="text-xl text-dirty-white">{state.current || "Nothing being researched"}</p>
                    <div className="mt-3 h-2 bg-gray-dark">
                        <div className="h-2 bg-orange" style={{width: `${Math.min(100, percent)}%`}}/>
                    </div>
                    <p className="hint mt-2">{percent}%</p>
                    {state.queue?.length > 0 && (
                        <>
                            <p className="text-sm text-gray-light mt-4">Queued</p>
                            <p className="text-dirty-white">{state.queue.join(" → ")}</p>
                        </>
                    )}
                </>
            }/>

            <Panel title="Shared levels" description="The highest level any server has reached. Every server below it is raised to it." flush={true} content={
                <div className="max-h-[28rem] overflow-y-auto">
                    <DataTable
                        columns={[
                            {key: "tech", label: "Technology"},
                            {key: "level", label: "Level"},
                        ]}
                        rows={levels}
                        rowKey={row => row.tech}
                        empty="No level-based technologies yet."
                    />
                </div>
            }/>

            <Panel title="Completed research" description={state.history_note} flush={true} content={
                <div className="max-h-[28rem] overflow-y-auto">
                    <DataTable
                        columns={[{key: "name", label: "Technology"}]}
                        rows={(state.researched || []).map(item => ({name: item}))}
                        rowKey={row => row.name}
                        empty="No technologies completed yet."
                    />
                </div>
            }/>
        </>
    );
};

export default Research;
