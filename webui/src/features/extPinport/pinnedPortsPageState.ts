import type { PinportListQuery } from "./query";
import type { PinportStatus } from "./types";

export type PinnedPortsFilters = {
  status: PinportStatus | "";
  country: string;
  label: string;
};

type PinnedPortsPageState = {
  draft: PinnedPortsFilters;
  filters: PinnedPortsFilters;
  page: number;
  pageSize: number;
};

const emptyFilters: PinnedPortsFilters = { status: "", country: "", label: "" };

export function initPinnedPortsPageState(pageSize: number): PinnedPortsPageState {
  return { draft: emptyFilters, filters: emptyFilters, page: 0, pageSize };
}

export function applyFilters(state: PinnedPortsPageState): PinnedPortsPageState {
  const { status, country, label } = state.draft;
  return {
    ...state,
    filters: { status, country: country.trim().toLowerCase(), label: label.trim() },
    page: 0,
  };
}

export function resetFilters(state: PinnedPortsPageState): PinnedPortsPageState {
  return initPinnedPortsPageState(state.pageSize);
}

export function setPage(state: PinnedPortsPageState, page: number): PinnedPortsPageState {
  return { ...state, page };
}

export function setPageSize(state: PinnedPortsPageState, pageSize: number): PinnedPortsPageState {
  return { ...state, page: 0, pageSize };
}

export function toListQuery({ filters, page, pageSize }: PinnedPortsPageState): PinportListQuery {
  return { ...filters, limit: pageSize, offset: page * pageSize };
}
