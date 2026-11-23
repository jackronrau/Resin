import type { S5Hint } from "../extPinport/s5Actions";
import type { NodeSummary } from "../nodes/types";

export { NodeS5Actions } from "../extPinport/NodeS5Actions";

export function nodeS5Hint(
  listItems: readonly Pick<NodeSummary, "node_hash" | "egress_ip" | "pinned_ports">[],
  detailNode: Pick<NodeSummary, "node_hash">,
): S5Hint | undefined {
  const row = listItems.find((item) => item.node_hash === detailNode.node_hash);
  return row?.egress_ip ? { ip: row.egress_ip, ports: row.pinned_ports } : undefined;
}
