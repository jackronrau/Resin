import type { PinportStatus } from "./types";

export type PinportListQuery = {
  status?: PinportStatus | "";
  country?: string;
  label?: string;
  limit?: number;
  offset?: number;
};

export type PinportRecommendationsQuery = {
  force_shared?: boolean;
  limit?: number;
};

export function buildPinportListParams({ status, country, label, limit, offset }: PinportListQuery = {}): URLSearchParams {
  const params = new URLSearchParams();
  if (status) params.set("status", status);
  if (country) params.set("country", country);
  if (label) params.set("label", label);
  if (limit !== undefined) params.set("limit", String(limit));
  if (offset !== undefined) params.set("offset", String(offset));
  return params;
}

export function buildPinportRecommendationsParams(
  { force_shared, limit }: PinportRecommendationsQuery = {},
): URLSearchParams {
  const params = new URLSearchParams();
  if (force_shared === true) params.set("force_shared", "true");
  if (limit !== undefined) params.set("limit", String(limit));
  return params;
}
