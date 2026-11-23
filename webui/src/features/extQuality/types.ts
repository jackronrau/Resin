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

type QualitySourceStatus = {
  source: string;
  ok: boolean;
  status: number;
  ms: number;
  via: string;
  error: string;
};

type QualityCheckSummary = {
  risk: number | null;
  risk_level: string | null;
  risk_source: string | null;
  trust: number | null;
  verdict: string | null;
};

type JsonValue = null | boolean | number | string | JsonValue[] | { [key: string]: JsonValue };

export type IpQualityDetail = IpQualitySummary & {
  sources: QualitySourceStatus[] | null;
  check_summary: QualityCheckSummary | null;
  raw: JsonValue;
};

export type IpQualityStats = {
  queue: { high: number; healthy: number; other: number };
  in_flight: number;
  completed: number;
  status_counts: Partial<Record<QualityStatus, number>>;
  service: {
    url: string;
    healthy: boolean | null;
    last_health_at_ns: number;
    last_health_error: string | null;
    consecutive_failures: number;
    last_check_at_ns: number;
    last_check_error: string | null;
  };
  queue_length: number;
};

export type PageResponse<T> = { items: T[]; total: number; limit: number; offset: number };

export type NodeQualityFields = {
  quality_score: number | null;
  quality_usage: QualityUsage | null;
  quality_native: boolean | null;
  quality_usage_disputed?: boolean | null;
};
