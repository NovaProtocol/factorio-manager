import Axios from "axios";
import { getSelectedNode } from "./node";

const client = Axios.create({
    withCredentials: true,
    headers: {
        'Content-Type': 'application/json'
    }
});

// The calls that are about one server, and so are routed to that server's node:
// /api/saves/list becomes /api/n/nauvis/saves/list, and the manager answers it from
// the node rather than from a directory of its own.
//
// It happens here, once, so no page has to know that servers are separate machines.
const NODE_SCOPED = [
    "/api/saves/",
    "/api/server/",
    "/api/settings",
    "/api/config",
    "/api/game-settings",
    "/api/log/",
    "/api/command"
];

client.interceptors.request.use(config => {
    if(!config.url || !NODE_SCOPED.some(prefix => config.url.startsWith(prefix))) {
        return config;
    }

    const selected = getSelectedNode();
    if(!selected) {
        window.flash("Choose a server first", "red");
        return Promise.reject(new Error("no server selected"));
    }

    config.url = config.url.replace(/^\/api/, `/api/n/${encodeURIComponent(selected)}`);
    return config;
});

client.interceptors.response.use(res => res, err => {
    // A request the interceptor refused has no response at all, and reading a status
    // off it is what turns a clear message into a blank page.
    if(!err.response) {
        return Promise.reject(err);
    }

    if(err.response.status === 502) {
        window.flash("Service not available", "red");
    } else if (err.response.status !== 401) {
        window.flash(err.response.data, "red");
    }
    return Promise.reject(err);
});

export default client;