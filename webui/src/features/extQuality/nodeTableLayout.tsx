import { flexRender, type ColumnDef } from "@tanstack/react-table";
import "./nodeTable.css";

export const NODE_TABLE_WRAP_CLASS = "ext-nodes-table-wrap";

const shortColumns = new Set([
  "region",
  "egress_ip",
  "quality_score",
  "quality_usage",
  "pinned_ports",
  "reference_latency_ms",
  "last_latency_probe_attempt",
  "failure_count",
  "status",
  "created_at",
  "actions",
]);

// Like DataTable, the layout accepts columns with different accessor value types.
// eslint-disable-next-line @typescript-eslint/no-explicit-any
export function withNodeTableLayout<TData>(columns: readonly ColumnDef<TData, any>[]) {
  return columns.map((column) => {
    const accessorKey = "accessorKey" in column && typeof column.accessorKey === "string"
      ? column.accessorKey
      : undefined;
    const id = column.id ?? accessorKey;
    if (id === undefined || (id !== "tag" && !shortColumns.has(id))) {
      return column;
    }

    const header = column.header ?? accessorKey ?? ("accessorFn" in column ? id : null);
    const cellClass = id === "tag" ? "ext-node-name-cell" : "ext-nowrap";

    return {
      ...column,
      id,
      header: (context) => <div className="ext-nowrap">{flexRender(header, context)}</div>,
      cell: (context) => (
        <div className={cellClass}>
          {column.cell === undefined
            ? context.renderValue()?.toString?.()
            : flexRender(column.cell, context)}
        </div>
      ),
    } satisfies ColumnDef<TData>;
  });
}
