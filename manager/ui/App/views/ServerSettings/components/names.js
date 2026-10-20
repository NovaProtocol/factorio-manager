// The name a server is shown under.
//
// A planet does not have an IP; the instance does. So the core servers read as
// "<Planet> Server" (and "Space Server"), while a custom server keeps the name its owner
// gave it -- that name is the label of its button on the in-game map.
const title = value => (value ? value.charAt(0).toUpperCase() + value.slice(1) : value);

export const instanceName = instance => {
    if (!instance) {
        return "";
    }
    if (instance.kind === "custom") {
        return instance.name;
    }
    if (instance.kind === "space" || instance.id === "space") {
        return "Space Server";
    }
    return `${title(instance.id)} Server`;
};

export default instanceName;
