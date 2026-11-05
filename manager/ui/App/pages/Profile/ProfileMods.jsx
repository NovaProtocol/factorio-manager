import React from "react";
import Mods from "../../views/Mods/Mods";
import {useAuth} from "../../context/AuthContext";
import {useFleet} from "../../context/FleetContext";

const ProfileMods = () => {
    const {user} = useAuth();
    const fleet = useFleet();
    return <Mods serverStatus={{running: fleet.allRunning}} currentUser={user}/>;
};

export default ProfileMods;
