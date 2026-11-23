import { expect, test } from "vitest";
import { formatDateTime } from "../../lib/time";
import {
  mapIpQualityDetail,
  mapIpQualityList,
  mapIpQualityStats,
  mapIpQualitySummary,
  mapNodeQuality,
  SERVICE_ABNORMAL_FAILURE_THRESHOLD,
} from "./mapping";
import detail from "./testdata/detail.json";
import list from "./testdata/list.json";
import nodes from "./testdata/nodes.json";
import stats from "./testdata/stats.json";
import failedStats from "./testdata/stats_check_failed.json";
import type { IpQualityDetail, IpQualitySummary, NodeQualityFields, PageResponse } from "./types";

const listResponse = list as PageResponse<IpQualitySummary>;
const detailResponse = detail as IpQualityDetail;

test("maps a quality list and retains its pagination", () => {
  const page = mapIpQualityList(listResponse);
  expect(page).toMatchObject({ total: 4, limit: 50, offset: 0 });
  expect(page.items).toHaveLength(4);
  expect(page.items[0]).toEqual({
    ip: "192.0.2.10",
    status: "ok",
    statusKey: "检测成功",
    scoreDisplay: 88,
    scoreTier: "high",
    usageKey: "家宽",
    usageDisputed: true,
    usageDisputedKey: "IP 类型有争议",
    nativeKey: "原生",
    country: "US",
    asnText: "AS64500 Example Broadband",
    blacklistHits: 0,
    sourceCount: 3,
    checkedAt: formatDateTime("2025-01-01T00:00:00.123Z"),
    updatedAt: formatDateTime("2025-01-01T00:00:00.456Z"),
  });
  expect(page.items[1]).toMatchObject({ usageKey: "未知", nativeKey: "未知", checkedAt: null, country: null, asnText: null });
  expect(page.items[2]).toMatchObject({ usageKey: "机房", nativeKey: "非原生", country: "DE", asnText: "AS64501" });
});

test.each([
  ["pending", "待检测"],
  ["insufficient_sources", "检测来源不足"],
  ["failed", "检测失败"],
])("keeps the %s status label separate from the missing score", (status, label) => {
  const summary = listResponse.items.find((item) => item.status === status)!;
  expect(summary.score).toBeNull();
  expect(mapIpQualitySummary(summary)).toMatchObject({ statusKey: label, scoreDisplay: null, scoreTier: "unrated" });
  expect(mapIpQualitySummary({ ...summary, score: 0 }).scoreDisplay).toBeNull();
});

test("displays a measured zero and handles an absent score or ASN", () => {
  const summary = listResponse.items[0];
  expect(mapIpQualitySummary({ ...summary, score: 0 })).toMatchObject({ scoreDisplay: 0, scoreTier: "low" });
  expect(mapIpQualitySummary({ ...summary, score: null, asn: null })).toMatchObject({
    scoreDisplay: null, scoreTier: "unrated", asnText: "Example Broadband",
  });
});

test("maps source diagnostics, check summary, and one indented raw JSON value", () => {
  const view = mapIpQualityDetail(detailResponse);
  expect(view).toMatchObject(mapIpQualitySummary(detailResponse));
  expect(view.sourceRows).toEqual([
    { source: "ippure", ok: true, status: 200, latency: "263 ms", via: "direct", error: "—" },
    { source: "ipsuper", ok: false, status: 503, latency: "4010 ms", via: "socks5", error: "unavailable" },
    { source: "net_coffee", ok: true, status: 200, latency: "524 ms", via: "direct", error: "—" },
  ]);
  expect(view.checkSummary).toEqual({ risk: 12, riskLevel: "low", trust: "—", verdict: "clean" });
  expect(view.rawJson).toBe(JSON.stringify(detail.raw, null, 2));
  expect(mapIpQualityDetail({ ...detailResponse, raw: false }).rawJson).toBe("false");
});

test("shows placeholders for absent diagnostics and preserves zero scores and latency", () => {
  expect(mapIpQualityDetail({ ...detailResponse, sources: null, check_summary: null, raw: null })).toMatchObject({
    sourceRows: [],
    checkSummary: { risk: "—", riskLevel: "—", trust: "—", verdict: "—" },
    rawJson: null,
  });
  const view = mapIpQualityDetail({
    ...detailResponse,
    sources: [{ source: "ippure", ok: false, status: 0, ms: 0, via: "", error: "timeout" }],
    check_summary: { risk: 0, risk_level: null, risk_source: null, trust: 0, verdict: null },
  });
  expect(view.sourceRows).toEqual([
    { source: "ippure", ok: false, status: "—", latency: "0 ms", via: "—", error: "timeout" },
  ]);
  expect(view.checkSummary).toEqual({ risk: 0, riskLevel: "—", trust: 0, verdict: "—" });
});

test("maps the four KPIs and ordered status percentages", () => {
  expect(mapIpQualityStats(stats)).toEqual({
    queue: { high: 1, healthy: 2, other: 3 },
    queueLength: 6,
    inFlight: 2,
    completed: 8,
    failed: 1,
    distribution: [
      { status: "ok", count: 5, percent: expect.closeTo(35.714) },
      { status: "insufficient_sources", count: 2, percent: expect.closeTo(14.286) },
      { status: "failed", count: 1, percent: expect.closeTo(7.143) },
      { status: "pending", count: 6, percent: expect.closeTo(42.857) },
    ],
    service: {
      state: "normal",
      hostname: "example.test",
      lastHealthAt: formatDateTime("2025-01-01T00:00:00.456Z"),
      consecutiveFailures: 0,
      error: null,
    },
  });
});

test("uses zero percentages for an empty status distribution", () => {
  const view = mapIpQualityStats({ ...stats, status_counts: {} });
  expect(view.failed).toBe(0);
  expect(view.distribution.map(({ count, percent }) => [count, percent])).toEqual([
    [0, 0], [0, 0], [0, 0], [0, 0],
  ]);
});

test("uses 10 consecutive failures as the abnormal threshold", () => {
  expect(SERVICE_ABNORMAL_FAILURE_THRESHOLD).toBe(10);
});

test.each([
  [false, 0, "abnormal"],
  [true, 0, "normal"],
  [true, 1, "degraded"],
  [true, 9, "degraded"],
  [true, 10, "abnormal"],
  [null, 0, "normal"],
  [null, 1, "degraded"],
  [null, 9, "degraded"],
  [null, 10, "abnormal"],
] as const)("maps healthy=%s and %i consecutive failures to %s", (healthy, consecutiveFailures, state) => {
  const service = { ...stats.service, healthy, consecutive_failures: consecutiveFailures };
  expect(mapIpQualityStats({ ...stats, service }).service).toMatchObject({
    state,
    consecutiveFailures,
  });
});

test("prefers the check error over the health error and extracts only the hostname", () => {
  const service = { ...failedStats.service, last_health_error: "Health probe timed out" };
  expect(mapIpQualityStats({ ...failedStats, service }).service).toEqual({
    state: "degraded",
    hostname: "checks.example.test",
    lastHealthAt: formatDateTime("2025-01-01T00:00:00.456Z"),
    consecutiveFailures: 3,
    error: "Service unavailable",
  });
});

test("falls back to the health error when there is no check error", () => {
  const service = {
    ...stats.service,
    healthy: false,
    last_health_error: "Health probe timed out",
  };
  expect(mapIpQualityStats({ ...stats, service }).service).toMatchObject({
    state: "abnormal",
    consecutiveFailures: 0,
    error: "Health probe timed out",
  });
});

test("handles an unprobed service and an invalid service URL", () => {
  const service = { ...stats.service, url: "invalid", healthy: null, last_health_at_ns: 0 };
  expect(mapIpQualityStats({ ...stats, service }).service).toMatchObject({
    state: "normal",
    hostname: null,
    lastHealthAt: null,
  });
});

test("maps node quality fields and handles absent and null quality data", () => {
  expect((nodes.items as NodeQualityFields[]).map(mapNodeQuality)).toEqual([
    { scoreDisplay: 75, scoreTier: "medium", usageKey: "移动网络", nativeKey: "非原生" },
    { scoreDisplay: "未检测", scoreTier: "unrated", usageKey: "未知", nativeKey: "未知" },
    { scoreDisplay: 0, scoreTier: "low", usageKey: "商业网络", nativeKey: "原生" },
  ]);
  expect(mapNodeQuality({})).toEqual(mapNodeQuality({ quality_score: null, quality_usage: null, quality_native: null }));
});
