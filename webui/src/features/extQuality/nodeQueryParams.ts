import { QUALITY_USAGES } from "./types";
import type { QualityUsage } from "./types";

export type NodeQualityFilters = {
  minScore?: number;
  maxScore?: number;
  usage?: readonly QualityUsage[];
  native?: boolean;
  pinned?: boolean;
};

export type NodeQualitySort = {
  sort_by: "quality_score" | "quality_usage" | "quality_native";
  sort_order: "asc" | "desc";
};

export function isQualitySort(value: string | null): value is NodeQualitySort["sort_by"] {
  return value === "quality_score" || value === "quality_usage" || value === "quality_native";
}

function isUsage(value: string): value is QualityUsage {
  return QUALITY_USAGES.some((usage) => usage === value);
}

function parseScore(value: string | null, key: string): number | undefined {
  if (value === null) return undefined;
  const score = Number(value);
  if (!/^[+-]?\d+$/.test(value) || score < 0 || score > 100) {
    throw new RangeError(`${key} must be an integer from 0 to 100`);
  }
  return score === 0 ? 0 : score;
}

function validateRange(minScore?: number, maxScore?: number): void {
  if (minScore !== undefined && maxScore !== undefined && minScore > maxScore) {
    throw new RangeError("min_quality_score must be <= max_quality_score");
  }
}

function parseNative(value: string): boolean {
  if (["1", "t", "T", "true", "TRUE", "True"].includes(value)) return true;
  if (["0", "f", "F", "false", "FALSE", "False"].includes(value)) return false;
  throw new RangeError("quality_native must be true or false");
}

export function parseNodeQualityParams(params: URLSearchParams): {
  filters: NodeQualityFilters;
  sort?: NodeQualitySort;
} {
  const filters: NodeQualityFilters = {};
  const minScore = parseScore(params.get("min_quality_score"), "min_quality_score");
  const maxScore = parseScore(params.get("max_quality_score"), "max_quality_score");
  validateRange(minScore, maxScore);
  if (minScore !== undefined) filters.minScore = minScore;
  if (maxScore !== undefined) filters.maxScore = maxScore;

  const usage = params.get("quality_usage");
  if (usage !== null) {
    const values = usage.split(",").map((value) => value.trim());
    if (!values.every(isUsage)) {
      throw new RangeError(`quality_usage must be a comma-separated list of ${QUALITY_USAGES.join(", ")}`);
    }
    filters.usage = values;
  }

  const native = params.get("quality_native");
  if (native !== null) filters.native = parseNative(native);

  const pinned = params.get("has_pinned_port");
  if (pinned !== null) {
    if (pinned !== "true" && pinned !== "false") {
      throw new RangeError("has_pinned_port must be true or false");
    }
    filters.pinned = pinned === "true";
  }

  const sort_by = params.get("sort_by");
  if (!isQualitySort(sort_by)) return { filters };

  const sort_order = (params.get("sort_order") || "asc").toLowerCase();
  if (sort_order !== "asc" && sort_order !== "desc") {
    throw new RangeError("sort_order must be asc or desc");
  }
  return { filters, sort: { sort_by, sort_order } };
}

function setOrDelete(params: URLSearchParams, key: string, value: string | undefined): void {
  if (value === undefined) params.delete(key);
  else params.set(key, value);
}

export function applyNodeQualityParams(
  params: URLSearchParams,
  filters: NodeQualityFilters,
  sort?: NodeQualitySort,
): URLSearchParams {
  const { minScore, maxScore, usage, native, pinned } = filters;
  const changes = new URLSearchParams();
  if (minScore !== undefined) changes.set("min_quality_score", String(minScore));
  if (maxScore !== undefined) changes.set("max_quality_score", String(maxScore));
  if (usage?.length) changes.set("quality_usage", usage.join(","));
  if (native !== undefined) changes.set("quality_native", String(native));
  if (pinned !== undefined) changes.set("has_pinned_port", String(pinned));
  parseNodeQualityParams(changes);

  for (const key of ["min_quality_score", "max_quality_score", "quality_usage", "quality_native", "has_pinned_port"]) {
    setOrDelete(params, key, changes.get(key) ?? undefined);
  }
  if (sort) {
    params.set("sort_by", sort.sort_by);
    params.set("sort_order", sort.sort_order);
  } else if (isQualitySort(params.get("sort_by"))) {
    params.delete("sort_by");
    params.delete("sort_order");
  }
  return params;
}
