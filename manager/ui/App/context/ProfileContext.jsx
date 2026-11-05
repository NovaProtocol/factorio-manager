import React, {createContext, useCallback, useContext, useEffect, useMemo, useState} from "react";
import profilesResource from "../../api/resources/profiles";
import {useAuth} from "./AuthContext";

const ProfileContext = createContext(null);

export const ProfileProvider = ({children}) => {
    const {user} = useAuth();
    const [profiles, setProfiles] = useState([]);
    const [active, setActive] = useState(null);

    const refresh = useCallback(async () => {
        const [list, current] = await Promise.all([
            profilesResource.list().catch(() => []),
            profilesResource.active().catch(() => null),
        ]);
        setProfiles(Array.isArray(list) ? list : []);
        setActive(current);
        return {list, current};
    }, []);

    useEffect(() => {
        if (user) {
            refresh();
        }
    }, [user, refresh]);

    const create = useCallback(async name => {
        const created = await profilesResource.create(name);
        await refresh();
        return created;
    }, [refresh]);

    const activate = useCallback(async name => {
        const answer = await profilesResource.activate(name);
        await refresh();
        return answer;
    }, [refresh]);

    const remove = useCallback(async name => {
        await profilesResource.remove(name);
        await refresh();
    }, [refresh]);

    const importProfile = useCallback(async (name, file, onProgress) => {
        const answer = await profilesResource.import(name, file, onProgress);
        await refresh();
        return answer;
    }, [refresh]);

    const value = useMemo(() => ({
        profiles, active, refresh, create, activate, remove, importProfile,
    }), [profiles, active, refresh, create, activate, remove, importProfile]);

    return <ProfileContext.Provider value={value}>{children}</ProfileContext.Provider>;
};

export const useProfile = () => useContext(ProfileContext);
