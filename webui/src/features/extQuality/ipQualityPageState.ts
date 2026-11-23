import { buildIpQualityListParams } from "./ipQualityQuery";
import type { IpQualityListQuery } from "./ipQualityQuery";
import type { QualityStatus } from "./types";

export type IpQualityFilters = Omit<IpQualityListQuery, "sort_by" | "sort_order" | "offset" | "limit">;
export type IpQualitySortKey = NonNullable<IpQualityListQuery["sort_by"]>;

export type IpQualityPageState = {
  filters: IpQualityFilters;
  sort: {
    by: IpQualitySortKey;
    order: NonNullable<IpQualityListQuery["sort_order"]>;
  };
  offset: number;
  limit: number;
};

export function initIpQualityPageState(limit: number): IpQualityPageState {
  return { filters: {}, sort: { by: "checked_at", order: "desc" }, offset: 0, limit };
}

export function setFilter(state: IpQualityPageState, filters: IpQualityFilters): IpQualityPageState {
  return { ...state, filters, offset: 0 };
}

export function setStatusFilter(state: IpQualityPageState, status: QualityStatus): IpQualityPageState {
  return setFilter(state, { ...state.filters, status });
}

export function toggleSort(state: IpQualityPageState, by: IpQualitySortKey): IpQualityPageState {
  const order = state.sort.by === by && state.sort.order === "asc" ? "desc" : "asc";
  return { ...state, sort: { by, order }, offset: 0 };
}

export function setPage(state: IpQualityPageState, page: number): IpQualityPageState {
  return { ...state, offset: page * state.limit };
}

export function setPageSize(state: IpQualityPageState, limit: number): IpQualityPageState {
  return { ...state, offset: 0, limit };
}

export function toListParams({ filters, sort, offset, limit }: IpQualityPageState): URLSearchParams {
  return buildIpQualityListParams({ ...filters, sort_by: sort.by, sort_order: sort.order, offset, limit });
}
