export const QUALITY_STATUSES = ["pending", "ok", "insufficient_sources", "failed"] as const;
export type QualityStatus = (typeof QUALITY_STATUSES)[number];

export const QUALITY_USAGES = ["mobile", "hosting", "residential", "business"] as const;
export type QualityUsage = (typeof QUALITY_USAGES)[number];

export type IpQualitySummary = {
  ip: string;
  status: QualityStatus;
  score: number | null;
  usage: QualityUsage | null;
  usage_disputed: boolean;
  is_native: boolean | null;
  country: string | null;
  asn: number | null;
  as_org: string | null;
  blacklist_hits: number | null;
  source_count: number;
  checked_at_ns: number;
  updated_at_ns: number;
};

export type QualityRiskScore = { source: string; value: number };

type JsonValue = null | boolean | number | string | JsonValue[] | { [key: string]: JsonValue };

export type IpQualityDetail = IpQualitySummary & {
  risk_scores: QualityRiskScore[] | null;
  raw: Record<string, JsonValue> | null;
};

export type IpQualityStats = {
  queue: { high: number; healthy: number; other: number };
  in_flight: number;
  completed: number;
  status_counts: Record<QualityStatus, number>;
  sources: Record<string, { enabled: boolean; consecutive_failures: number }>;
  queue_length: number;
};

export type PageResponse<T> = { items: T[]; total: number; limit: number; offset: number };

export type NodeQualityFields = {
  quality_score: number | null;
  quality_usage: QualityUsage | null;
  quality_native: boolean | null;
  quality_usage_disputed?: boolean | null;
};
