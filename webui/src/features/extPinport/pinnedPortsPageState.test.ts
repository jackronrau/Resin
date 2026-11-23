import { expect, test } from "vitest";
import { buildPinportListParams } from "./query";
import {
  applyFilters,
  initPinnedPortsPageState,
  resetFilters,
  resolveDeepLinkPort,
  setPage,
  setPageSize,
  toListQuery,
} from "./pinnedPortsPageState";

const params = (state: ReturnType<typeof initPinnedPortsPageState>) =>
  Object.fromEntries(buildPinportListParams(toListQuery(state)));

test("keeps draft filters out of the query until applied and then starts from page one", () => {
  const paged = setPage(initPinnedPortsPageState(20), 2);
  const draft = { status: "down", country: " US ", label: " office & lab " } as const;
  const edited = { ...paged, draft };
  expect(params(edited)).toEqual({ limit: "20", offset: "40" });

  const applied = applyFilters(edited);
  expect(applied.page).toBe(0);
  expect(params(applied)).toEqual({
    status: "down", country: "us", label: "office & lab", limit: "20", offset: "0",
  });
  expect(buildPinportListParams(toListQuery(applied)).toString()).toContain("label=office+%26+lab");

  const changed = applyFilters({ ...setPage(applied, 1), draft: { ...draft, status: "active" } });
  expect(params(changed)).toMatchObject({ status: "active", offset: "0" });
});

test("reset clears both draft and applied filters and preserves the page size", () => {
  const initial = initPinnedPortsPageState(50);
  const filtered = applyFilters({ ...initial, draft: { ...initial.draft, label: "office" } });
  const pending = { ...setPage(filtered, 3), draft: { ...filtered.draft, label: "lab" } };
  const reset = resetFilters(pending);
  expect(reset.draft).toEqual({ status: "", country: "", label: "" });
  expect(params(reset)).toEqual({ limit: "50", offset: "0" });
});

test("paging preserves applied filters and changing size returns to page one", () => {
  const initial = initPinnedPortsPageState(20);
  const filtered = applyFilters({ ...initial, draft: { ...initial.draft, status: "degraded" } });
  const paged = setPage(filtered, 3);
  expect(params(paged)).toEqual({ status: "degraded", limit: "20", offset: "60" });

  const resized = setPageSize(paged, 50);
  expect(params(resized)).toEqual({ status: "degraded", limit: "50", offset: "0" });
  expect(params(setPage(resized, 1))).toEqual({ status: "degraded", limit: "50", offset: "50" });
});

const ports = [{ id: "port-one", port: 20000 }, { id: "port-two", port: 20001 }];

test("resolveDeepLinkPort finds the ID for the requested port number", () => {
  expect(resolveDeepLinkPort("?view=all&port=20001", ports)).toEqual({ id: "port-two" });
});

test("resolveDeepLinkPort returns the port number when no binding matches", () => {
  expect(resolveDeepLinkPort("?port=20002", ports)).toEqual({ notFound: 20002 });
});

test("resolveDeepLinkPort ignores a missing port parameter", () => {
  expect(resolveDeepLinkPort("?view=all", ports)).toBeUndefined();
});

test.each(["", "abc", "1.5", "0", "65536", "2e4", "0x4e20"])(
  "resolveDeepLinkPort ignores invalid port %j",
  (value) => {
    expect(resolveDeepLinkPort(`?port=${value}`, ports)).toBeUndefined();
  },
);
