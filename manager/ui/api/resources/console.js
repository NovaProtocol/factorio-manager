import client from "../client";

// One console line on the selected server.
//
// Over HTTP rather than the websocket: the socket carries every server's output into
// one room, and a command has to name the server it is for.
export default {
    send: async command => {
        const response = await client.post('/api/command', {command});
        return response.data;
    }
}
