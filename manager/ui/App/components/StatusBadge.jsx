import React from "react";

const TONES = {
    running: "bg-green text-black",
    stopped: "bg-gray-light text-black",
    warning: "bg-orange text-black",
    error: "bg-red text-black",
};

const StatusBadge = ({tone = "stopped", children}) => (
    <span className={`inline-block px-2 py-0.5 text-xs font-bold ${TONES[tone] || TONES.stopped}`}>
        {children}
    </span>
);

export default StatusBadge;
