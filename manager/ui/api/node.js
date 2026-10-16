// Which server the few remaining per-machine calls go to.
//
// The interface is about the fleet, not about a server, so this is not something anybody
// chooses. It is set once to whichever server is first and kept, purely so that the calls
// which still have to name a machine have one to name.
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
