import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import { expect, test, vi } from "vitest";
import i18n from "../../i18n";
import { mapPinport } from "./mapping";
import { PinnedPortsTable } from "./PinnedPortsTable";
import port from "./testdata/port.json";
import type { Pinport } from "./types";

function renderTable(ports: Pinport[]) {
  return renderToStaticMarkup(
    <MemoryRouter>
      <PinnedPortsTable
        ports={ports.map(mapPinport)}
        selectedIds={new Set()}
        actionsDisabled={false}
        onToggleSelection={vi.fn()}
        onOpen={vi.fn()}
        onToggleEnabled={vi.fn()}
        onDelete={vi.fn()}
        showS5Toast={vi.fn()}
      />
    </MemoryRouter>,
  );
}

test("shows a listen warning in status and recommendations in the actions for the down row", () => {
  const listenError = "address already in use";
  const healthy = { ...port, status: "active" } satisfies Pinport;
  const down = { ...healthy, id: "down-port", port: healthy.port + 1, status: "down", listen_error: listenError } satisfies Pinport;
  const markup = renderTable([down, healthy]);

  const headers = Array.from(markup.matchAll(/<th\b[^>]*>(.*?)<\/th>/g), (match) => match[1]);
  expect(headers).toEqual(["", "端口", "状态", "出口 IP", "国家/地区", "质量", "健康节点", "连接数", "流量", "备注", "操作"]);
  expect(markup).not.toContain("监听错误");

  const rows = Array.from(markup.matchAll(/<tr\b[^>]*data-status="[^"]+"[^>]*>(.*?)<\/tr>/g), (match) =>
    Array.from(match[1].matchAll(/<td\b[^>]*>(.*?)<\/td>/g), (cell) => cell[1]),
  );
  expect(rows).toHaveLength(2);
  const [downCells, healthyCells] = rows;
  const statusColumn = headers.indexOf("状态");
  const actionsColumn = headers.indexOf("操作");

  expect(downCells[statusColumn]).not.toContain("<button");
  expect(downCells[statusColumn]).toContain(`title="${listenError}"`);
  expect(downCells[statusColumn]).toContain(`aria-label="${listenError}"`);
  expect(downCells[statusColumn]).toContain("<svg");
  expect(healthyCells[statusColumn]).not.toContain("<svg");
  expect(downCells[actionsColumn]).toMatch(/<button[^>]*>查看推荐<\/button>/);
  expect(healthyCells[actionsColumn]).not.toContain("查看推荐");
  expect(healthyCells[actionsColumn]).toContain("复制 SOCKS5 链接");
});

test("uses the short English column labels", async () => {
  const locale = i18n.language;
  await i18n.changeLanguage("en-US");
  try {
    const markup = renderTable([]);
    expect(markup).toContain('<th scope="col">Healthy</th>');
    expect(markup).toContain('<th scope="col">Conns</th>');
    expect(markup).toContain('<th scope="col">Traffic</th>');
  } finally {
    await i18n.changeLanguage(locale);
  }
});
