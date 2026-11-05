import React from "react";

// State-driven tabs for panels that are not routes. The visual language is the same .tab
// class the route tabs use.
const TabButtons = ({items, active, onChange}) => (
    <div className="flex flex-wrap gap-1 mb-3" role="tablist">
        {items.map(item => (
            <button key={item.key}
                    type="button"
                    role="tab"
                    aria-selected={item.key === active}
                    className={`tab ${item.key === active ? "tab-active" : ""}`}
                    onClick={() => onChange(item.key)}>
                {item.label}
            </button>
        ))}
    </div>
);

export default TabButtons;
