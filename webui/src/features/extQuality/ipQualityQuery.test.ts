import { expect, test } from "vitest";
import { buildIpQualityListParams } from "./ipQualityQuery";

test("builds all IP quality list filters, sorting, and pagination", () => {
  const params = buildIpQualityListParams({
    min_score: 0,
    max_score: 100,
    usage: ["residential", "mobile"],
    native: false,
    country: " US ",
    asn: 64500,
    status: "ok",
    sort_by: "asn",
    sort_order: "desc",
    limit: 25,
    offset: 0,
  });

  expect(Object.fromEntries(params)).toEqual({
    min_score: "0",
    max_score: "100",
    usage: "residential,mobile",
    native: "false",
    country: "us",
    asn: "64500",
    status: "ok",
    sort_by: "asn",
    sort_order: "desc",
    limit: "25",
    offset: "0",
  });
});

test("omits empty values and values outside the country code format", () => {
  expect(buildIpQualityListParams().toString()).toBe("");
  expect(buildIpQualityListParams({ usage: [], country: "  ", asn: undefined }).toString()).toBe("");
  expect(buildIpQualityListParams({ country: "USA", offset: 10 }).toString()).toBe("offset=10");
  expect(buildIpQualityListParams({ country: "1a" }).has("country")).toBe(false);
});
