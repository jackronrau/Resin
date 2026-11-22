import { expect, test } from "vitest";
import { createIpQualityApi } from "./client";
import { nodesLink } from "./requests";
import type { IpQualityRequest } from "./requests";
import detail from "./testdata/detail.json";
import list from "./testdata/list.json";
import stats from "./testdata/stats.json";

test("forwards GET and POST descriptors to the request function", async () => {
  const responses = [list, list, stats, detail, undefined];
  const calls: IpQualityRequest[] = [];
  const api = createIpQualityApi(async <T>(path: string, { method }: { method: IpQualityRequest["method"] }) => {
    calls.push({ path, method });
    return responses.shift() as T;
  });

  expect(await api.list()).toEqual(list);
  expect(await api.list({ country: "US" })).toEqual(list);
  expect(await api.stats()).toEqual(stats);
  expect(await api.detail("192.0.2.10")).toEqual(detail);
  expect(await api.recheck("192.0.2.10")).toBeUndefined();
  expect(calls).toEqual([
    { method: "GET", path: "/api/v1/ext/ip-quality" },
    { method: "GET", path: "/api/v1/ext/ip-quality?country=us" },
    { method: "GET", path: "/api/v1/ext/ip-quality/stats" },
    { method: "GET", path: "/api/v1/ext/ip-quality/192.0.2.10" },
    { method: "POST", path: "/api/v1/ext/ip-quality/192.0.2.10/actions/recheck" },
  ]);
});

test("encodes the IP as one path segment or query value", async () => {
  const ip = "192.0.2.10/?&";
  const paths: string[] = [];
  const api = createIpQualityApi(async <T>(path: string) => {
    paths.push(path);
    return undefined as T;
  });
  await api.detail(ip);
  await api.recheck(ip);
  expect(paths).toEqual([
    "/api/v1/ext/ip-quality/192.0.2.10%2F%3F%26",
    "/api/v1/ext/ip-quality/192.0.2.10%2F%3F%26/actions/recheck",
  ]);
  expect(nodesLink("192.0.2.10")).toBe("/nodes?egress_ip=192.0.2.10");
  expect(nodesLink(ip)).toBe("/nodes?egress_ip=192.0.2.10%2F%3F%26");
});
