import React from "react";
import {NavLink} from "react-router-dom";

// URL-driven tabs: the route is the state, so a refresh keeps the tab and the back button
// works. They are buttons, not clickable spans, and carry the ARIA state a tab needs.
const Tabs = ({items}) => (
    <div className="flex flex-wrap gap-1 border-b border-gray-medium mb-4" role="tablist">
        {items.map(item => (
            <NavLink key={item.to}
                     to={item.to}
                     end={item.end}
                     role="tab"
                     className={({isActive}) => `tab ${isActive ? "tab-active" : ""}`}>
                {item.label}
            </NavLink>
        ))}
    </div>
);

export default Tabs;
