import type { NodeSortBy, SortOrder } from "../nodes/types";
import { applyNodeQualityParams, isQualitySort, parseNodeQualityParams } from "./nodeQueryParams";
import type { NodeQualityFilters } from "./nodeQueryParams";

type NodeSort = {
  sortBy: NodeSortBy;
  sortOrder: SortOrder;
};

type NodeQualityState = {
  draft: NodeQualityFilters;
  applied: NodeQualityFilters;
  sort: NodeSort;
};

const defaultSort: NodeSort = { sortBy: "tag", sortOrder: "asc" };
const upstreamSortKeys = ["tag", "created_at", "failure_count", "region"] as const;

export function initNodeQualityState(search: string): NodeQualityState {
  const params = new URLSearchParams(search);
  const requestedKey = params.get("sort_by");
  const upstreamKey = upstreamSortKeys.find((key) => key === requestedKey);
  const requestedOrder = params.get("sort_order")?.toLowerCase() === "desc" ? "desc" : "asc";
  const sortParams = new URLSearchParams({ sort_by: requestedKey ?? "", sort_order: requestedOrder });
  const qualitySort = parseNodeQualityParams(sortParams).sort;
  let sort = defaultSort;
  if (qualitySort) {
    sort = { sortBy: qualitySort.sort_by, sortOrder: qualitySort.sort_order };
  } else if (upstreamKey) {
    sort = { sortBy: upstreamKey, sortOrder: requestedOrder };
  }

  // A malformed filter should not prevent the node list from loading.
  params.delete("sort_by");
  let applied: NodeQualityFilters = {};
  try {
    applied = parseNodeQualityParams(params).filters;
  } catch (error) {
    if (!(error instanceof RangeError)) throw error;
  }

  return { draft: applied, applied, sort };
}

export function applyQualityDraft(state: NodeQualityState): NodeQualityState {
  return { ...state, applied: state.draft };
}

export function resetNodeQualityState(state: NodeQualityState): NodeQualityState {
  return {
    draft: {},
    applied: {},
    sort: isQualitySort(state.sort.sortBy) ? defaultSort : state.sort,
  };
}

export function changeNodeSort(state: NodeQualityState, key: NodeSortBy): NodeQualityState {
  const sortOrder = state.sort.sortBy === key && state.sort.sortOrder === "asc" ? "desc" : "asc";
  return { ...state, sort: { sortBy: key, sortOrder } };
}

export function buildNodeListParams(
  baseParams: URLSearchParams,
  applied: NodeQualityFilters,
  { sortBy = defaultSort.sortBy, sortOrder = defaultSort.sortOrder }: Partial<NodeSort>,
): URLSearchParams {
  const params = new URLSearchParams(baseParams);
  params.set("sort_by", sortBy);
  params.set("sort_order", sortOrder);
  const qualitySort = isQualitySort(sortBy) ? { sort_by: sortBy, sort_order: sortOrder } : undefined;
  return applyNodeQualityParams(params, applied, qualitySort);
}
