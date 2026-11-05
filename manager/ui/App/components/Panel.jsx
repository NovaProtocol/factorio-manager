import React from "react";

// One panel for every page: the same header size, the same body treatment, and an
// optional description under the title. `flush` is for tables and lists that need the
// full width of the body.
const Panel = ({title, description, content, children, actions, className = "", flush = false}) => (
    <div className={`accentuated rounded-sm bg-gray-dark shadow-xl pb-4 ${className}`}>
        {(title || description) &&
            <div className="px-4 py-2">
                {title && <div className="panel-title">{title}</div>}
                {description && <p className="hint mt-1">{description}</p>}
            </div>}
        <div className={`text-white bg-gray-medium shadow-inner mx-4 min-w-0 ${flush ? "" : "px-6 pt-4 pb-6"}`}>
            {children !== undefined ? children : content}
        </div>
        {actions &&
            <div className="panel-actions mx-4 pt-4">
                {actions}
            </div>}
    </div>
);

export default Panel;
