import { renderToStaticMarkup } from "react-dom/server";
import { expect, test } from "vitest";
import { formatDateTime } from "../../lib/time";
import { IpQualityStatsCard } from "./IpQualityStatsCard";
import stats from "./testdata/stats.json";
import failedStats from "./testdata/stats_check_failed.json";
import type { IpQualityStats } from "./types";

function renderCard(stats: IpQualityStats) {
  return renderToStaticMarkup(
    <IpQualityStatsCard stats={stats} isError={false} selectedStatus="ok" onStatusSelect={() => {}} />,
  );
}

test("renders the queue header, service pill, four KPIs, and ordered distribution", () => {
  const html = renderCard(stats);
  expect(html).toContain("<h3>检测队列</h3>");
  expect(html).toContain('class="badge badge-success ip-quality-service-status"');
  expect(html).toContain("<span>服务正常</span><span>example.test</span>");
  expect(html).toContain("上次健康检查 " + formatDateTime("2025-01-01T00:00:00.456Z"));
  expect(html).not.toContain("连续失败");
  expect(html.match(/<dt>[^<]+<\/dt>/g)).toEqual([
    "<dt>等待检测</dt>", "<dt>检测中</dt>", "<dt>本次启动已完成</dt>", "<dt>检测失败</dt>",
  ]);
  expect(html).toContain("<dd>6<small>高优先 1 · 健康节点 2 · 其他 3</small></dd>");
  expect(html).toContain("<dt>检测中</dt><dd>2</dd>");
  expect(html).toContain("<dt>本次启动已完成</dt><dd>8</dd>");
  expect(html).toContain("<dt>检测失败</dt><dd>1</dd>");
  expect(html).toContain('class="ip-quality-distribution-bar"');
  expect(Array.from(html.matchAll(/class="badge badge-(\w+) ip-quality-distribution-segment"/g), ([, color]) => color))
    .toEqual(["success", "warning", "danger", "muted"]);
  expect(Array.from(html.matchAll(/aria-pressed="(\w+)"><span class="badge badge-(\w+)">([^<]+)<\/span><\/button>/g),
    ([, pressed, color, label]) => [pressed, color, label])).toEqual([
    ["true", "success", "检测成功 5"],
    ["false", "warning", "检测来源不足 2"],
    ["false", "danger", "检测失败 1"],
    ["false", "muted", "待检测 6"],
  ]);
  expect(html).not.toMatch(/队列优先级|<h4>状态<\/h4>|ip-quality-source/);
});

test("shows the check error and failure count when the health probe was successful", () => {
  const html = renderCard(failedStats);
  expect(html).toContain('class="badge badge-danger ip-quality-service-status" title="Service unavailable"');
  expect(html).toContain("<span>服务异常</span><span>checks.example.test</span>");
  expect(html).toContain("<span>连续失败 3 次</span>");
  expect(html).not.toContain('class="badge badge-warning ip-quality-distribution-segment"');
  expect(html).toContain('<span class="badge badge-warning">检测来源不足 0</span>');
});
