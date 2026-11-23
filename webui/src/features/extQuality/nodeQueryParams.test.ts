import { expect, test } from "vitest";
import { applyNodeQualityParams, parseNodeQualityParams } from "./nodeQueryParams";
import type { NodeQualityFilters, NodeQualitySort } from "./nodeQueryParams";

test.each(["quality_score", "quality_usage", "quality_native"] as const)(
  "sets, parses, and clears filters and the %s sort alongside existing node filters",
  (sort_by) => {
    const existing = { region: "us", egress_ip: "192.0.2.10", platform_id: "platform-1" };
    const params = new URLSearchParams(existing);
    const filters: NodeQualityFilters = { minScore: 0, maxScore: 100, usage: ["mobile", "business"], native: false };
    const sort: NodeQualitySort = { sort_by, sort_order: "desc" };

    expect(applyNodeQualityParams(params, filters, sort)).toBe(params);
    expect(Object.fromEntries(params)).toEqual({
      ...existing,
      min_quality_score: "0",
      max_quality_score: "100",
      quality_usage: "mobile,business",
      quality_native: "false",
      sort_by,
      sort_order: "desc",
    });
    expect(parseNodeQualityParams(params)).toEqual({ filters, sort });
    expect(applyNodeQualityParams(params, { usage: [] }).toString()).toBe(new URLSearchParams(existing).toString());
    expect(parseNodeQualityParams(params)).toEqual({ filters: {} });
  },
);

test("preserves the tag sort when setting and clearing quality filters", () => {
  const params = new URLSearchParams("region=de&sort_by=tag&sort_order=desc");
  expect(parseNodeQualityParams(params)).toEqual({ filters: {} });
  applyNodeQualityParams(params, { minScore: 50, native: true });
  expect(parseNodeQualityParams(params)).toEqual({ filters: { minScore: 50, native: true } });
  applyNodeQualityParams(params, {});
  expect(Object.fromEntries(params)).toEqual({ region: "de", sort_by: "tag", sort_order: "desc" });
});

test("reads Go-compatible filter values and defaults a quality sort to ascending", () => {
  const params = new URLSearchParams("min_quality_score=%2B050&quality_usage=hosting%2C+residential&quality_native=F&sort_by=quality_usage");
  expect(parseNodeQualityParams(params)).toEqual({
    filters: { minScore: 50, usage: ["hosting", "residential"], native: false },
    sort: { sort_by: "quality_usage", sort_order: "asc" },
  });
  params.set("sort_order", "DESC");
  expect(parseNodeQualityParams(params).sort?.sort_order).toBe("desc");
});

test.each([
  ["min_quality_score=-1", "min_quality_score"],
  ["min_quality_score=", "min_quality_score"],
  ["max_quality_score=101", "max_quality_score"],
  ["max_quality_score=70.5", "max_quality_score"],
  ["min_quality_score=90&max_quality_score=70", "min_quality_score"],
  ["quality_usage=mobile,unknown", "quality_usage"],
  ["quality_usage=mobile,", "quality_usage"],
  ["quality_native=maybe", "quality_native"],
  ["sort_by=quality_score&sort_order=up", "sort_order"],
])("rejects invalid node URL parameters (%s)", (query, key) => {
  expect(() => parseNodeQualityParams(new URLSearchParams(query))).toThrow(key);
});

test("validates new filters before changing existing parameters", () => {
  const params = new URLSearchParams("region=us&max_quality_score=80");
  expect(() => applyNodeQualityParams(params, { minScore: 90, maxScore: 50 })).toThrow(RangeError);
  expect(params.toString()).toBe("region=us&max_quality_score=80");
});

test.each([true, false])("round-trips has_pinned_port=%s and removes it for All", (pinned) => {
  const params = new URLSearchParams("region=us");
  applyNodeQualityParams(params, { pinned });
  expect(params.get("has_pinned_port")).toBe(String(pinned));
  expect(parseNodeQualityParams(params)).toEqual({ filters: { pinned } });

  applyNodeQualityParams(params, {});
  expect(params.toString()).toBe("region=us");
});

test.each(["1", "t", "TRUE", " true", ""])("rejects has_pinned_port=%j", (value) => {
  expect(() => parseNodeQualityParams(new URLSearchParams({ has_pinned_port: value }))).toThrow(RangeError);
});
