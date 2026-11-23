import { expect, test } from "vitest";
import { nodeS5Hint } from "./nodeS5";

const detailNode = { node_hash: "selected", egress_ip: "192.0.2.1", pinned_ports: [] };
const otherRow = { node_hash: "other", egress_ip: detailNode.egress_ip, pinned_ports: [10002] };

test("uses the IP and ports from the list row with the same node hash", () => {
  const selectedRow = { node_hash: detailNode.node_hash, egress_ip: "192.0.2.2", pinned_ports: [10001] };

  expect(nodeS5Hint([otherRow, selectedRow], detailNode)).toEqual({ ip: "192.0.2.2", ports: [10001] });
});

test("returns no hint when the selected node is absent from the list", () => {
  expect(nodeS5Hint([otherRow], detailNode)).toBeUndefined();
});
