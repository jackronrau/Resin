import { expect, test } from "vitest";
import { initIpQualityPageState, setFilter, setPage, setPageSize, toListParams, toggleSort } from "./ipQualityPageState";

test("applies all filters, resets offset and builds the list params", () => {
  const initial = initIpQualityPageState(20);
  const paged = setPage(initial, 2);
  expect(paged.offset).toBe(40);
  expect(toListParams(paged).get("offset")).toBe("40");

  const filtered = setFilter(paged, {
    min_score: 0,
    max_score: 85,
    usage: ["mobile", "residential"],
    native: false,
    country: "US",
    asn: 64500,
    status: "ok",
  });

  expect(filtered.offset).toBe(0);
  expect(Object.fromEntries(toListParams(filtered))).toEqual({
    min_score: "0",
    max_score: "85",
    usage: "mobile,residential",
    native: "false",
    country: "us",
    asn: "64500",
    status: "ok",
    sort_by: "checked_at",
    sort_order: "desc",
    limit: "20",
    offset: "0",
  });
  expect(toListParams(setFilter(filtered, {})).has("status")).toBe(false);
});

test("switches the sort column and reverses its order on the next click", () => {
  const paged = setPage(initIpQualityPageState(20), 2);
  const ascending = toggleSort(paged, "score");
  expect(ascending.offset).toBe(0);
  expect(toListParams(ascending).get("sort_by")).toBe("score");
  expect(toListParams(ascending).get("sort_order")).toBe("asc");
  expect(toListParams(toggleSort(ascending, "score")).get("sort_order")).toBe("desc");
});

test("uses the current limit for the offset and resets the page when the limit changes", () => {
  const paged = setPage(initIpQualityPageState(20), 3);
  expect(paged.offset).toBe(60);

  const resized = setPageSize(paged, 50);
  expect(resized.offset).toBe(0);
  expect(toListParams(resized).get("limit")).toBe("50");
  expect(toListParams(setPage(resized, 3)).get("offset")).toBe("150");
});
