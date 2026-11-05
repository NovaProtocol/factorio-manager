import Axios from "axios";

// The interface is about the fleet and the active profile; no page names a server for
// routing any more. Node-scoped calls are gone, so the client is deliberately plain.
const client = Axios.create({
    withCredentials: true,
    headers: {
        "Content-Type": "application/json",
    },
});

client.interceptors.response.use(
    response => response,
    error => {
        if (!error.response) {
            return Promise.reject(error);
        }

        if (error.response.status === 502) {
            window.flash("Service not available", "red");
        } else if (error.response.status !== 401) {
            window.flash(error.response.data, "red");
        }
        return Promise.reject(error);
    },
);

export default client;
