import { expect, test } from "vitest";
import { formatDateTime } from "../../lib/time";
import { mapIpQualityDetail, mapIpQualityList, mapIpQualityStats, mapIpQualitySummary, mapNodeQuality } from "./mapping";
import detail from "./testdata/detail.json";
import list from "./testdata/list.json";
import nodes from "./testdata/nodes.json";
import stats from "./testdata/stats.json";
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
    nativeKey: "近似原生",
    country: "US",
    asnText: "AS64500 Example Broadband",
    blacklistHits: 0,
    sourceCount: 3,
    checkedAt: formatDateTime("2025-01-01T00:00:00.123Z"),
    updatedAt: formatDateTime("2025-01-01T00:00:00.456Z"),
  });
  expect(page.items[1]).toMatchObject({ usageKey: "未知", nativeKey: "未知", checkedAt: null, country: null, asnText: null });
  expect(page.items[2]).toMatchObject({ usageKey: "机房", nativeKey: "近似非原生", country: "DE", asnText: "AS64501" });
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

test("maps source risk rows and alphabetizes and indents raw JSON", () => {
  const view = mapIpQualityDetail(detailResponse);
  expect(view).toMatchObject(mapIpQualitySummary(detailResponse));
  expect(view.riskRows).toEqual([
    { source: "proxycheck", value: 12 },
    { source: "scamalytics", value: 16 },
    { source: "dnsbl", value: 0 },
  ]);
  expect(view.rawEntries).toEqual([
    { source: "dnsbl", json: '{\n  "hits": 0\n}' },
    { source: "proxycheck", json: '{\n  "192.0.2.10": {\n    "risk": 12,\n    "type": "Residential"\n  }\n}' },
    { source: "scamalytics", json: '{\n  "score": 16,\n  "risk": "low"\n}' },
  ]);
  expect(mapIpQualityDetail({ ...detailResponse, risk_scores: null, raw: null })).toMatchObject({ riskRows: [], rawEntries: [] });
});

test("maps queue, per-status counts, and source availability", () => {
  expect(mapIpQualityStats(stats)).toEqual({
    queue: { high: 1, healthy: 2, other: 3 },
    queueLength: 6,
    inFlight: 2,
    completed: 8,
    statusCounts: { pending: 6, ok: 5, insufficient_sources: 2, failed: 1 },
    sources: [
      { source: "proxycheck", enabled: true, consecutiveFailures: 0 },
      { source: "scamalytics", enabled: false, consecutiveFailures: 3 },
    ],
  });
});

test("maps node quality fields and handles absent and null quality data", () => {
  expect((nodes.items as NodeQualityFields[]).map(mapNodeQuality)).toEqual([
    { scoreDisplay: 75, scoreTier: "medium", usageKey: "移动网络", nativeKey: "近似非原生" },
    { scoreDisplay: "未检测", scoreTier: "unrated", usageKey: "未知", nativeKey: "未知" },
    { scoreDisplay: 0, scoreTier: "low", usageKey: "商业网络", nativeKey: "近似原生" },
  ]);
  expect(mapNodeQuality({})).toEqual(mapNodeQuality({ quality_score: null, quality_usage: null, quality_native: null }));
});
