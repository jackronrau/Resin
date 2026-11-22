import { expect, test } from "vitest";
import { createIpQualityApi } from "./client";
import { isRecheckSettled, runRecheck } from "./recheck";
import type { IpQualityRequest } from "./requests";

const ip = "192.0.2.10";

test("POSTs to the recheck action and accepts an empty 202 response", async () => {
  const calls: IpQualityRequest[] = [];
  const api = createIpQualityApi(async <T>(path: string, { method }: { method: IpQualityRequest["method"] }) => {
    calls.push({ path, method });
    return undefined as T;
  });

  expect(await runRecheck(api, ip)).toBe("accepted");
  expect(calls).toEqual([{ method: "POST", path: "/api/v1/ext/ip-quality/192.0.2.10/actions/recheck" }]);
});

test("recognizes a 404 by its status property", async () => {
  const api = createIpQualityApi(async () => {
    throw { status: 404 };
  });

  expect(await runRecheck(api, ip)).toBe("not_found");
});

test("reports request failures without a 404 status as errors", async () => {
  const api = createIpQualityApi(async () => {
    throw new Error("network failure");
  });

  expect(await runRecheck(api, ip)).toBe("error");
});

test("settles when either timestamp differs from the baseline taken before POST", () => {
  const baseline = { checked_at_ns: 0, updated_at_ns: 10 };

  expect(isRecheckSettled(baseline, undefined)).toBe(false);
  expect(isRecheckSettled(baseline, { ...baseline })).toBe(false);
  expect(isRecheckSettled(baseline, { ...baseline, checked_at_ns: 20 })).toBe(true);
  expect(isRecheckSettled(baseline, { ...baseline, updated_at_ns: 30 })).toBe(true);
});
