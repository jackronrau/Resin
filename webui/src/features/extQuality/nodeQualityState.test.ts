import { expect, test } from "vitest";
import {
  applyQualityDraft,
  buildNodeListParams,
  changeNodeSort,
  initNodeQualityState,
  resetNodeQualityState,
} from "./nodeQualityState";

const baseFilters = { region: "us", egress_ip: "192.0.2.10", platform_id: "platform-1" };
const qualityFilters = {
  min_quality_score: "0",
  max_quality_score: "100",
  quality_usage: "mobile,hosting",
  quality_native: "false",
  has_pinned_port: "false",
};
const qualitySort = { sort_by: "quality_score", sort_order: "desc" };
const search = new URLSearchParams({ ...baseFilters, ...qualityFilters, ...qualitySort });

test("initializes quality filters and descending quality sort from the URL and sends the same parameters", () => {
  const state = initNodeQualityState(`?${search}`);
  expect(state).toEqual({
    draft: { minScore: 0, maxScore: 100, usage: ["mobile", "hosting"], native: false, pinned: false },
    applied: { minScore: 0, maxScore: 100, usage: ["mobile", "hosting"], native: false, pinned: false },
    sort: { sortBy: "quality_score", sortOrder: "desc" },
  });
  expect(Object.fromEntries(buildNodeListParams(new URLSearchParams(baseFilters), state.applied, state.sort)))
    .toEqual(Object.fromEntries(search));
});

test("applying the draft replaces the quality filters in requests", () => {
  const state = initNodeQualityState(search.toString());
  const editing = { ...state, draft: { minScore: 65, usage: ["residential", "business"] as const, native: true } };
  expect(Object.fromEntries(buildNodeListParams(search, editing.applied, editing.sort))).toEqual(Object.fromEntries(search));

  const applied = applyQualityDraft(editing);
  expect(Object.fromEntries(buildNodeListParams(search, applied.applied, applied.sort))).toEqual({
    ...baseFilters,
    ...qualitySort,
    min_quality_score: "65",
    quality_usage: "residential,business",
    quality_native: "true",
  });
  expect(search.get("max_quality_score")).toBe("100");
});

test.each(["quality_score", "quality_usage", "quality_native"] as const)(
  "toggles %s and switches to an upstream sort in the request",
  (key) => {
    const state = initNodeQualityState(new URLSearchParams(qualityFilters).toString());
    const ascending = changeNodeSort(state, key);
    const descending = changeNodeSort(ascending, key);
    const toggled = changeNodeSort(descending, key);
    const switched = changeNodeSort(descending, "created_at");

    for (const [next, sort_by, sort_order] of [
      [state, "tag", "asc"],
      [ascending, key, "asc"],
      [descending, key, "desc"],
      [toggled, key, "asc"],
      [switched, "created_at", "asc"],
    ] as const) {
      expect(Object.fromEntries(buildNodeListParams(search, next.applied, next.sort))).toEqual({
        ...baseFilters,
        ...qualityFilters,
        sort_by,
        sort_order,
      });
    }
  },
);

test("reset clears quality filters and restores tag ascending from a quality sort", () => {
  const state = initNodeQualityState(search.toString());
  const reset = resetNodeQualityState(state);
  expect(reset.draft).toEqual({});
  expect(Object.fromEntries(buildNodeListParams(search, reset.applied, reset.sort))).toEqual({
    ...baseFilters,
    sort_by: "tag",
    sort_order: "asc",
  });
});

test("reset clears quality filters and preserves created_at descending", () => {
  const upstreamSearch = new URLSearchParams({ ...baseFilters, ...qualityFilters, sort_by: "created_at", sort_order: "desc" });
  const state = initNodeQualityState(upstreamSearch.toString());
  const reset = resetNodeQualityState(state);
  expect(reset.draft).toEqual({});
  expect(Object.fromEntries(buildNodeListParams(upstreamSearch, reset.applied, reset.sort))).toEqual({
    ...baseFilters,
    sort_by: "created_at",
    sort_order: "desc",
  });
});

test("a malformed quality filter leaves the page usable with the requested sort", () => {
  const state = initNodeQualityState("?min_quality_score=101&sort_by=quality_score&sort_order=desc");
  expect(state).toEqual({ draft: {}, applied: {}, sort: { sortBy: "quality_score", sortOrder: "desc" } });
});
