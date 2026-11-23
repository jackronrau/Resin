import { expect, test, vi } from "vitest";
import { apiRequest } from "../../lib/api-client";
import { getNode, listNodes } from "../nodes/api";
import nodes from "./testdata/nodes.json";

vi.mock("../../lib/api-client", () => ({ apiRequest: vi.fn() }));

test("defaults omitted pinned_ports on node detail to an empty list", async () => {
  const node = nodes.items[0];
  vi.mocked(apiRequest).mockResolvedValueOnce(node);

  expect((await getNode(node.node_hash)).pinned_ports).toEqual([]);
});

test("normalizes null pinned_ports and preserves list bindings", async () => {
  vi.mocked(apiRequest).mockResolvedValueOnce({
    ...nodes,
    items: [
      { ...nodes.items[0], pinned_ports: null },
      { ...nodes.items[1], pinned_ports: [10001, 10002] },
    ],
  });

  const page = await listNodes({});
  expect(page.items.map(({ pinned_ports }) => pinned_ports)).toEqual([[], [10001, 10002]]);
});
