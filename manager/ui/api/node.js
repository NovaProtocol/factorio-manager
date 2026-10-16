// Which server the interface is looking at.
//
// Every page is about one of the fleet's servers, so this is the one piece of state
// the whole interface shares. It lives in localStorage rather than in memory so a
// reload -- which a deploy causes -- does not send you back to an arbitrary server.
const STORAGE_KEY = "selected-node";

const listeners = new Set();

export const getSelectedNode = () => window.localStorage.getItem(STORAGE_KEY) || "";

export const setSelectedNode = id => {
    window.localStorage.setItem(STORAGE_KEY, id);
    listeners.forEach(listener => listener(id));
};

export const onNodeChange = listener => {
    listeners.add(listener);
    return () => listeners.delete(listener);
};
