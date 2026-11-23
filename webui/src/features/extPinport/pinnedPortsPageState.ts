import type { PinportListQuery } from "./query";
import type { Pinport, PinportStatus } from "./types";
import { validatePort } from "./validation";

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

export function parseDeepLinkPort(value: string | null): number | undefined {
  if (value === null || !/^\d+$/.test(value)) return undefined;

  const port = Number(value);
  return validatePort(port) ? port : undefined;
}

export function resolveDeepLinkPort(search: string, ports: readonly Pick<Pinport, "port" | "id">[]) {
  const port = parseDeepLinkPort(new URLSearchParams(search).get("port"));
  if (port === undefined) return undefined;

  const match = ports.find((item) => item.port === port);
  return match ? { id: match.id } : { notFound: port };
}
