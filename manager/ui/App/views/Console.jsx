import Panel from "../components/Panel";
import React, {useEffect, useRef, useState} from "react";
import socket from "../../api/socket";
import consoleResource from "../../api/resources/console";

// One server's console.
//
// The socket carries every server's output into one room now, so each line arrives
// tagged with the server it came from and this filters to the one being looked at.
// Sending a command goes over HTTP instead, because a command has to name a server
// and the socket's control messages do not.
const Console = ({serverStatus, selected}) => {

    const [logs, setLogs] = useState([]);
    const consoleInput = useRef(null);

    useEffect(() => {

        const appendLog = raw => {
            let entry;
            try {
                entry = JSON.parse(raw);
            } catch (e) {
                entry = {node: null, line: raw};
            }

            if (entry.node && selected && entry.node !== selected) {
                return;
            }

            setLogs(lines => [...lines, entry.line]);
        }

        socket.on('gamelog', appendLog)
        socket.emit('log subscribe')
        consoleInput.current?.focus();

        return () => {
            socket.off('gamelog', appendLog);
            socket.emit("log unsubscribe")
        }
    }, [selected]);

    return (
        <Panel
            title="Console"
            content={
                serverStatus.running
                    ? <>
                        <ul>
                            {logs?.map((log, i) => (<li key={i}>{log}</li>))}
                        </ul>
                        <input type="text"
                               className="shadow appearance-none border w-full py-2 px-3 text-black"
                               ref={consoleInput}
                               onKeyDown={async e => {
                                   if (e.key === "Enter" && consoleInput.current.value) {
                                       const command = consoleInput.current.value;
                                       consoleInput.current.value = "";

                                       const answer = await consoleResource.send(command);
                                       if (answer?.output) {
                                           setLogs(lines => [...lines, answer.output]);
                                       }
                                   }
                               }}
                        />
                    </>
                    : <p className="text-red-light pt-4">
                        The console is not available, because Factorio is not running.
                    </p>
            }
        />
    )
}

export default Console;
