// The whole sidebar, in one place. The router and the rendered navigation read this, so a
// link cannot exist on one and not the other.
export const NAVIGATION = [
    {label: "Control", to: "/control", end: true},
    {label: "Profile", to: "/profile", end: false},
    {label: "Logs", to: "/logs", end: true},
    {label: "Runtime", to: "/runtime", end: false},
];
