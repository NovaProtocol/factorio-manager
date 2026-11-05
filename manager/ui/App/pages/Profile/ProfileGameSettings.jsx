import React from "react";
import GameSettings from "../../views/GameSettings";
import {useFleet} from "../../context/FleetContext";

const ProfileGameSettings = () => {
    const fleet = useFleet();
    return <GameSettings serverStatus={{running: fleet.anyRunning}}/>;
};

export default ProfileGameSettings;
