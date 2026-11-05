import React from "react";
import Mods from "../../views/Mods/Mods";
import {useAuth} from "../../context/AuthContext";

const ProfileMods = () => {
    const {user} = useAuth();
    return <Mods currentUser={user}/>;
};

export default ProfileMods;
