import Mod from "./Mod";
import React from "react";


const ModList = ({mods, factorioVersion, updateMod, toggleMod, deleteMod, addUpdatableMod = null, disabled = false, serversRunning = false}) => {

    return (
        <div className="overflow-x-auto w-full">
            <table className="w-full">
                <thead>
                <tr>
                    <th className="table-head">Name</th>
                    <th className="table-head">Enabled</th>
                    <th className="table-head">Compatibility</th>
                    <th className="table-head">Mod Version</th>
                    <th className="table-head">Factorio Version</th>
                    <th className="table-head"/>
                </tr>
                </thead>
                <tbody>
                {
                    factorioVersion !== null && mods.map(
                        (mod, i) =>
                            <Mod mod={mod} key={i}
                                 updateMod={updateMod}
                                 toggleMod={toggleMod}
                                 deleteMod={deleteMod}
                                 addUpdatableMod={addUpdatableMod}
                                 factorioVersion={factorioVersion}
                                 disabled={disabled}
                                 serversRunning={serversRunning}
                            />
                    )
                }
                </tbody>
            </table>
        </div>
    )
}

export default ModList;