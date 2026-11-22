import type { QualityStatus, QualityUsage } from "./types";

export type IpQualityListQuery = {
  min_score?: number;
  max_score?: number;
  usage?: readonly QualityUsage[];
  native?: boolean;
  country?: string;
  asn?: number;
  status?: QualityStatus;
  sort_by?: "score" | "checked_at" | "country" | "asn";
  sort_order?: "asc" | "desc";
  limit?: number;
  offset?: number;
};

export function buildIpQualityListParams(query: IpQualityListQuery = {}): URLSearchParams {
  const country = query.country?.trim().toLowerCase();
  const fields = {
    min_score: query.min_score,
    max_score: query.max_score,
    usage: query.usage?.join(","),
    country: country && /^[a-z]{2}$/.test(country) ? country : undefined,
    native: query.native,
    asn: query.asn,
    status: query.status,
    sort_by: query.sort_by,
    sort_order: query.sort_order,
    limit: query.limit,
    offset: query.offset,
  };

  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(fields)) {
    if (value !== undefined && value !== "") params.set(key, String(value));
  }
  return params;
}
