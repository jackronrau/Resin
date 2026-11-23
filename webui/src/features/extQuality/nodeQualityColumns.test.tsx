import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import { expect, test } from "vitest";
import { DataTable } from "../../components/ui/DataTable";
import type { NodeSummary } from "../nodes/types";
import { createNodeQualityColumns } from "./NodeQualityColumns";

const node: NodeSummary = {
  node_hash: "node1",
  created_at: "2025-01-01T00:00:00Z",
  enabled: true,
  chain_proxy: false,
  has_outbound: true,
  failure_count: 0,
  tags: [],
  quality_score: 100,
  quality_usage: "residential",
  quality_native: true,
  quality_usage_disputed: true,
  pinned_ports: [],
};

function renderColumns(pinned_ports: number[]) {
  const columns = createNodeQualityColumns((key) => key, () => {}, () => "");
  return renderToStaticMarkup(
    <MemoryRouter>
      <DataTable columns={columns} data={[{ ...node, pinned_ports }]} />
    </MemoryRouter>,
  );
}

test("renders pinned ports as comma-separated links to the pinned ports page", () => {
  const html = renderColumns([10001, 10002]);
  expect(html).toContain('href="/pinned-ports?port=10001"');
  expect(html).toContain('href="/pinned-ports?port=10002"');
  expect(html).toContain('10001</span></a>, <a');
});

test("shows an em dash when the node has no pinned ports", () => {
  expect(renderColumns([])).toContain("<td>—</td>");
});

test("renders usage and native status in one IP type column with the disputed badge", () => {
  const html = renderColumns([]);
  expect(html).toContain("IP 类型");
  expect(html).toContain("家宽 · 近似原生");
  expect(html).toContain("有争议");
  expect(html).not.toContain("原生 IP（近似）");
});
