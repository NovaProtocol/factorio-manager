import React from "react";

// One table shape for every page: the same header treatment, the same cell spacing, and
// numbers aligned to the right where a column says so.
const DataTable = ({columns, rows, rowKey, empty = "Nothing to show yet.", className = "", size = "normal"}) => (
    <div className={`overflow-x-auto w-full ${className}`}>
        <table className={`w-full ${size === "large" ? "table-large" : ""}`}>
            <thead>
            <tr>
                {columns.map(column => (
                    <th key={column.key}
                        className={`table-head ${column.align === "right" ? "text-right" : "text-left"} ${column.className || ""}`}>
                        {column.label}
                    </th>
                ))}
            </tr>
            </thead>
            <tbody>
            {rows.map((row, index) => (
                <tr key={rowKey ? rowKey(row, index) : index} className="border-t border-gray-medium">
                    {columns.map(column => (
                        <td key={column.key}
                            className={`table-cell ${column.align === "right" ? "text-right tabular-nums" : ""} ${column.cellClassName || ""}`}>
                            {column.render ? column.render(row, index) : row[column.key]}
                        </td>
                    ))}
                </tr>
            ))}
            {rows.length === 0 &&
                <tr>
                    <td colSpan={columns.length} className="table-cell text-gray-light">{empty}</td>
                </tr>}
            </tbody>
        </table>
    </div>
);

export default DataTable;
