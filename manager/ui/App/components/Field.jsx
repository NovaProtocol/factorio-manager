import React from "react";

// A label, the control and an optional note share one layout everywhere.
const Field = ({label, hint, error, children, className = ""}) => (
    <div className={`form-row ${className}`}>
        {label && <label className="label">{label}</label>}
        {children}
        {hint && !error && <p className="hint mt-1">{hint}</p>}
        {error && <p className="mt-1 text-xs text-red-light">{error}</p>}
    </div>
);

export default Field;
