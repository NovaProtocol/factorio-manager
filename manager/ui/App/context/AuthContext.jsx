import React, {createContext, useCallback, useContext, useEffect, useState} from "react";
import userResource from "../../api/resources/user";

const AuthContext = createContext(null);

export const AuthProvider = ({children}) => {
    const [user, setUser] = useState(null);
    const [ready, setReady] = useState(false);

    useEffect(() => {
        let live = true;

        const check = async attempt => {
            try {
                const status = await userResource.status();
                if (!live) {
                    return;
                }
                setUser(status?.username ? status : null);
                setReady(true);
            } catch (error) {
                if (!live) {
                    return;
                }
                const refused = error?.response?.status === 401 || error?.response?.status === 403;
                if (!refused && attempt < 3) {
                    setTimeout(() => live && check(attempt + 1), attempt * 1000);
                    return;
                }
                setUser(null);
                setReady(true);
            }
        };

        check(1);
        return () => { live = false; };
    }, []);

    const login = useCallback(async credentials => {
        const current = await userResource.login(credentials);
        if (current?.username) {
            setUser(current);
        }
        return current;
    }, []);

    const logout = useCallback(async () => {
        await userResource.logout();
        setUser(null);
    }, []);

    return (
        <AuthContext.Provider value={{user, ready, login, logout, authenticated: Boolean(user)}}>
            {children}
        </AuthContext.Provider>
    );
};

export const useAuth = () => useContext(AuthContext);
