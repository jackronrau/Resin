import { formatNsTimestamp } from "./format";
import type { qualityCommonZhToEn } from "./i18n/common";
import type {
  IpQualityDetail,
  IpQualityStats,
  IpQualitySummary,
  NodeQualityFields,
  PageResponse,
  QualityStatus,
  QualityUsage,
} from "./types";

type LabelKey = keyof typeof qualityCommonZhToEn;
type ScoreTier = "high" | "medium" | "low" | "unrated";

const statusKeys = {
  pending: "待检测",
  ok: "检测成功",
  insufficient_sources: "检测来源不足",
  failed: "检测失败",
} as const satisfies Record<QualityStatus, LabelKey>;

export const statusVariants = {
  ok: "success",
  insufficient_sources: "warning",
  failed: "danger",
  pending: "muted",
} as const satisfies Record<QualityStatus, string>;

const distributionOrder = ["ok", "insufficient_sources", "failed", "pending"] as const;

export const SERVICE_ABNORMAL_FAILURE_THRESHOLD = 10;

const usageKeys = {
  mobile: "移动网络",
  hosting: "机房",
  residential: "家宽",
  business: "商业网络",
} as const satisfies Record<QualityUsage, LabelKey>;

function scoreTier(score: number | null): ScoreTier {
  if (score === null) return "unrated";
  if (score >= 80) return "high";
  if (score >= 60) return "medium";
  return "low";
}

export function usageKey(usage: QualityUsage | null): LabelKey {
  return usage === null ? "未知" : usageKeys[usage];
}

export function statusKey(status: QualityStatus) {
  return statusKeys[status];
}

function nativeKey(native: boolean | null): LabelKey {
  if (native === null) return "未知";
  return native ? "原生" : "非原生";
}

export function mapIpQualitySummary(summary: IpQualitySummary) {
  const score = summary.status === "ok" ? summary.score : null;
  const asn = summary.asn === null ? null : `AS${summary.asn}`;

  return {
    ip: summary.ip,
    status: summary.status,
    statusKey: statusKey(summary.status),
    scoreDisplay: score,
    scoreTier: scoreTier(score),
    usageKey: usageKey(summary.usage),
    usageDisputed: summary.usage_disputed,
    usageDisputedKey: summary.usage_disputed ? "IP 类型有争议" : null,
    nativeKey: nativeKey(summary.is_native),
    country: summary.country?.toUpperCase() ?? null,
    asnText: [asn, summary.as_org].filter(Boolean).join(" ") || null,
    blacklistHits: summary.blacklist_hits,
    sourceCount: summary.source_count,
    checkedAt: formatNsTimestamp(summary.checked_at_ns),
    updatedAt: formatNsTimestamp(summary.updated_at_ns),
  } as const;
}

export function mapIpQualityList(page: PageResponse<IpQualitySummary>) {
  return { ...page, items: page.items.map(mapIpQualitySummary) };
}

export function mapIpQualityDetail(detail: IpQualityDetail) {
  const summary = detail.check_summary;
  return {
    ...mapIpQualitySummary(detail),
    sourceRows: (detail.sources ?? []).map(({ source, ok, status, ms, via, error }) => ({
      source,
      ok,
      status: status || "—",
      latency: `${ms} ms`,
      via: via || "—",
      error: error || "—",
    })),
    checkSummary: {
      risk: summary?.risk ?? "—",
      riskLevel: summary?.risk_level || "—",
      trust: summary?.trust ?? "—",
      verdict: summary?.verdict || "—",
    },
    rawJson: detail.raw === null ? null : JSON.stringify(detail.raw, null, 2),
  };
}

function serviceHostname(url: string) {
  try {
    return new URL(url).hostname || null;
  } catch {
    return null;
  }
}

export function mapIpQualityStats(stats: IpQualityStats) {
  const counts = distributionOrder.map((status) => ({ status, count: stats.status_counts[status] ?? 0 }));
  const total = counts.reduce((sum, { count }) => sum + count, 0);
  const { service } = stats;
  const consecutiveFailures = service.consecutive_failures;
  const abnormal = service.healthy === false || consecutiveFailures >= SERVICE_ABNORMAL_FAILURE_THRESHOLD;

  return {
    queue: stats.queue,
    queueLength: stats.queue_length,
    inFlight: stats.in_flight,
    completed: stats.completed,
    failed: stats.status_counts.failed ?? 0,
    distribution: counts.map((entry) => ({
      ...entry,
      percent: total === 0 ? 0 : (entry.count / total) * 100,
    })),
    service: {
      state: abnormal ? "abnormal" : consecutiveFailures >= 1 ? "degraded" : "normal",
      hostname: serviceHostname(service.url),
      lastHealthAt: formatNsTimestamp(service.last_health_at_ns),
      consecutiveFailures,
      error: service.last_check_error ?? service.last_health_error,
    },
  } as const;
}

export function mapNodeQuality(node: Partial<NodeQualityFields>) {
  const score = node.quality_score ?? null;
  return {
    scoreDisplay: score ?? "未检测",
    scoreTier: scoreTier(score),
    usageKey: usageKey(node.quality_usage ?? null),
    nativeKey: nativeKey(node.quality_native ?? null),
  } as const;
}
