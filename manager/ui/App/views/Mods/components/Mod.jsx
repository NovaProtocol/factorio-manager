import {FontAwesomeIcon} from "@fortawesome/react-fontawesome";
import {
    faArrowCircleUp,
    faCheck,
    faSpinner,
    faTimes,
    faToggleOff,
    faToggleOn,
    faTrashAlt
} from "@fortawesome/free-solid-svg-icons";
import modsResource from "../../../../api/resources/mods";
import React, {useEffect, useState} from "react";
import {coerce, gt, satisfies} from "semver";

const Mod = ({mod, factorioVersion, toggleMod, deleteMod, updateMod, addUpdatableMod, disabled = false, serversRunning = false}) => {

    const [newVersion, setNewVersion] = useState(null)
    const [icon, setIcon] = useState(faArrowCircleUp)
    const isProtected = mod.protected || mod.name === "server-connector-mod" || mod.name === "multi-manager-debug"
    const canToggle = !disabled && !(serversRunning && isProtected)

    useEffect(() => {
        if (!disabled) {
            (async () => {
                const data = await modsResource.portal.info(mod.name)

                // A portal that could not answer is not an error here: no details means no update
                // is known, and the manager says so rather than failing the request (see
                // ModPortalModInfoHandler). Without this the page threw once per installed mod.
                if (!data || !Array.isArray(data.releases)) {
                    setNewVersion(null)
                    return
                }

                //get newest COMPATIBLE release
                let newestRelease;
                data.releases.forEach(release => {
                    if (
                        gt(
                            coerce(release.version),
                            coerce(mod.version)
                        ) && (
                            satisfies(factorioVersion, "~" + coerce(release.info_json.factorio_version).version) ||
                            (
                                satisfies(factorioVersion, "1.0.0") &&
                                satisfies(coerce(release.info_json.factorio_version), "0.18.x")
                            )
                        )
                    ) {
                        if (!newestRelease) {
                            newestRelease = release;
                        } else if (gt(coerce(release.version).version, coerce(newestRelease.version).version)) {
                            newestRelease = release;
                        }
                    }
                });

                if (newestRelease && newestRelease.version !== mod.version) {
                    const installableVersion = {
                        downloadUrl: newestRelease.download_url,
                        fileName: newestRelease.file_name,
                        modName: mod.name
                    }
                    setNewVersion(installableVersion);
                    if (addUpdatableMod !== null) {
                        addUpdatableMod(installableVersion)
                    }
                } else {
                    setNewVersion(null);
                }

            })().catch(() => setNewVersion(null));
        }
    }, [mod]);

    return (
        <tr className="py-1">
            <td className="table-cell">{mod.title}</td>
            <td className="table-cell">
                {
                    disabled
                        ?

                        mod.enabled
                            ? <FontAwesomeIcon className="text-green" icon={faCheck}/>
                            : <FontAwesomeIcon className="text-red" icon={faTimes}/>
                        :
                        mod.enabled
                            ? <FontAwesomeIcon className={`${canToggle ? "cursor-pointer hover:text-green-light" : "cursor-not-allowed opacity-50"} text-green`}
                                               title={canToggle ? undefined : "Stop every server before changing a required mod"}
                                               icon={faToggleOn}
                                               onClick={canToggle ? () => toggleMod(mod.name) : undefined}/>
                            :
                            <FontAwesomeIcon className={`${canToggle ? "cursor-pointer hover:text-red-light" : "cursor-not-allowed opacity-50"} text-red`}
                                             title={canToggle ? undefined : "Stop every server before changing a required mod"}
                                             icon={faToggleOff}
                                             onClick={canToggle ? () => toggleMod(mod.name) : undefined}/>
                }
            </td>
            <td className="table-cell">
                {mod.compatibility
                    ? <FontAwesomeIcon className="text-green" icon={faCheck}/>
                    : <FontAwesomeIcon className="text-red" icon={faTimes}/>
                }
            </td>
            <td className="table-cell">
                {mod.version}
                {!disabled && newVersion && <FontAwesomeIcon spin={icon === faSpinner}
                                                onClick={() => {
                                                    setIcon(faSpinner)
                                                    updateMod(newVersion)
                                                        .finally(() => setIcon(faArrowCircleUp))
                                                }}
                                                className="hover:text-orange cursor-pointer ml-1"
                                                icon={icon}/>}</td>
            <td className="table-cell">{mod.factorio_version}</td>
            {
                !disabled && !isProtected &&
                <td className="table-cell">
                    <FontAwesomeIcon className={"text-red cursor-pointer hover:text-red-light"}
                                     onClick={() => deleteMod(mod.name)} icon={faTrashAlt}/>
                </td>
            }
            {
                !disabled && isProtected &&
                <td className="table-cell text-gray-light" title="Required mods can be disabled but not removed">
                    <FontAwesomeIcon icon={faCheck}/>
                </td>
            }
        </tr>
    )
}

export default Mod;

