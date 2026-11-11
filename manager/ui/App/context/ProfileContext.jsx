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

    const create = useCallback(async (name, type) => {
        const created = await profilesResource.create(name, type);
        await refresh();
        return created;
    }, [refresh]);

    const createWorld = useCallback(async (name, type) => {
        const created = await profilesResource.createWorld(name, type);
        await refresh();
        return created;
    }, [refresh]);

    const convert = useCallback(async name => {
        const converted = await profilesResource.convert(name);
        await refresh();
        return converted;
    }, [refresh]);

    const activate = useCallback(async name => {
        const answer = await profilesResource.activate(name);
        await refresh();
        return answer;
    }, [refresh]);

    const remove = useCallback(async (name, code) => {
        await profilesResource.remove(name, code);
        await refresh();
    }, [refresh]);

    const rename = useCallback(async (name, next) => {
        const answer = await profilesResource.rename(name, next);
        await refresh();
        return answer;
    }, [refresh]);

    const importProfile = useCallback(async (name, file, type, onProgress) => {
        const answer = await profilesResource.import(name, file, type, onProgress);
        await refresh();
        return answer;
    }, [refresh]);

    const value = useMemo(() => ({
        profiles, active, refresh, create, createWorld, convert, activate, remove, rename, importProfile,
    }), [profiles, active, refresh, create, createWorld, convert, activate, remove, rename, importProfile]);

    return <ProfileContext.Provider value={value}>{children}</ProfileContext.Provider>;
};

export const useProfile = () => useContext(ProfileContext);
