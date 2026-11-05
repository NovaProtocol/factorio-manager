import React from "react";

// Every page starts here. The title, description and action bar are the same on every
// screen, so a page never invents its own heading size or spacing.
const Page = ({title, description, actions, children}) => (
    <div className="space-y-6">
        <div className="flex flex-wrap items-start justify-between gap-3">
            <div>
                <h1 className="page-title">{title}</h1>
                {description && <p className="page-description mt-1">{description}</p>}
            </div>
            {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
        </div>
        {children}
    </div>
);

export default Page;
