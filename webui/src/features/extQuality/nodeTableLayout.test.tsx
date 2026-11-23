import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createColumnHelper } from "@tanstack/react-table";
import { renderToStaticMarkup } from "react-dom/server";
import { I18nextProvider } from "react-i18next";
import { MemoryRouter } from "react-router-dom";
import { expect, test } from "vitest";
import { DataTable } from "../../components/ui/DataTable";
import i18n from "../../i18n";
import { NodesPage } from "../nodes/NodesPage";
import type { NodeSummary, PageResponse } from "../nodes/types";
import { withNodeTableLayout } from "./nodeTableLayout";

test("renders the node table layout on NodesPage", () => {
  const node: NodeSummary = {
    node_hash: "node1",
    display_tag: "Example node",
    chain_proxy: true,
    relay_node_tag: "Example relay",
    enabled: true,
    has_outbound: true,
    failure_count: 2,
    created_at: "2025-01-01T12:34:56Z",
    last_latency_probe_attempt: "2025-01-02T12:34:56Z",
    reference_latency_ms: 90,
    region: "US",
    egress_ip: "192.0.2.10",
    quality_score: 95,
    quality_usage: "residential",
    quality_native: true,
    pinned_ports: [20001],
    tags: [],
  };
  const page: PageResponse<NodeSummary> = {
    items: [node],
    total: 1,
    limit: 200,
    offset: 0,
    unique_egress_ips: 1,
    unique_healthy_egress_ips: 1,
  };
  const queryClient = new QueryClient({ defaultOptions: { queries: { enabled: false } } });
  queryClient.setQueryDefaults(["nodes"], { initialData: page });

  const html = renderToStaticMarkup(
    <MemoryRouter initialEntries={["/nodes"]}>
      <QueryClientProvider client={queryClient}>
        <I18nextProvider i18n={i18n}>
          <NodesPage />
        </I18nextProvider>
      </QueryClientProvider>
    </MemoryRouter>,
  );

  expect(html).toMatch(/<div class="data-table-wrap ext-nodes-table-wrap"><table\b/);

  const table = html.match(/<table\b[^>]*>.*?<\/table>/s)?.[0] ?? "";
  const headers = table.match(/<th\b[^>]*>.*?<\/th>/gs) ?? [];
  const cells = table.match(/<td\b[^>]*>.*?<\/td>/gs) ?? [];
  const labels = [
    "节点名", "区域", "出口 IP", "质量分", "IP 类型", "绑定端口",
    "参考延迟", "上次探测", "连续失败", "状态", "创建时间", "操作",
  ];
  const sortable = new Set(["节点名", "区域", "质量分", "IP 类型", "连续失败", "创建时间"]);

  expect(headers).toHaveLength(labels.length);
  expect(cells).toHaveLength(labels.length);
  labels.forEach((label, index) => {
    const header = headers[index];
    expect(header).toContain('<div class="ext-nowrap">');
    expect(header).toContain(label);
    if (sortable.has(label)) {
      expect(header).toMatch(new RegExp(
        `<div class="ext-nowrap"><button[^>]*class="table-sort-btn">${label}<span>[▲▼↕]</span></button>`,
      ));
    }
    expect(cells[index]).toContain(label === "节点名" ? 'class="ext-node-name-cell"' : 'class="ext-nowrap"');
  });

  expect(cells[0]).toContain('title="Example node">Example node</span>');
  expect(cells[0]).toContain('title="Example relay">线路：Example relay</small>');
  expect(cells[2]).toContain(">192.0.2.10</div>");
  expect(cells[5]).toMatch(/href="\/pinned-ports\?port=20001">.*?>20001<\//);
});

test("keeps default accessor values and string renderers inside the layout", () => {
  const col = createColumnHelper<{ tag: string; failure_count: number }>();
  const columns = withNodeTableLayout([
    col.accessor("tag", { header: "Name" }),
    col.accessor("failure_count", {}),
    col.display({ id: "status", header: "Status", cell: "Healthy" }),
  ]);
  const html = renderToStaticMarkup(<DataTable columns={columns} data={[{ tag: "Example node", failure_count: 0 }]} />);

  expect(html).toContain('<th><div class="ext-nowrap">Name</div></th>');
  expect(html).toContain('<th><div class="ext-nowrap">failure_count</div></th>');
  expect(html).toContain('<td><div class="ext-node-name-cell">Example node</div></td>');
  expect(html).toContain('<td><div class="ext-nowrap">0</div></td>');
  expect(html).toContain('<td><div class="ext-nowrap">Healthy</div></td>');
});
