import React from "react";

const EmptyState = ({title, description, action}) => (
    <div className="py-10 text-center">
        <p className="text-lg text-dirty-white font-bold">{title}</p>
        {description && <p className="mt-2 text-sm text-gray-light">{description}</p>}
        {action && <div className="mt-4 flex justify-center">{action}</div>}
    </div>
);

export default EmptyState;
