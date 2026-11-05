import React from "react";

const TONES = {
    working: "bg-green text-black",
    running: "bg-green text-black",
    stopped: "bg-gray-light text-black",
    starting: "bg-orange text-black",
    stopping: "bg-orange text-black",
    partial: "bg-orange text-black",
    warning: "bg-orange text-black",
    crashed: "bg-red text-black",
    error: "bg-red text-black",
    converting: "bg-orange text-black",
    "no-profile": "bg-gray-light text-black",
    "not-active": "bg-gray-light text-black",
    external: "bg-gray-light text-black",
};

const StatusBadge = ({tone = "stopped", children}) => (
    <span className={`inline-block px-2 py-0.5 text-xs font-bold ${TONES[tone] || TONES.stopped}`}>
        {children}
    </span>
);

export const toneFor = state => {
    switch (state) {
        case "working":
        case "running":
            return "working";
        case "starting":
        case "stopping":
        case "partial":
        case "converting":
            return "starting";
        case "crashed":
            return "crashed";
        case "no-profile":
            return "stopped";
        default:
            return "stopped";
    }
};

export default StatusBadge;
