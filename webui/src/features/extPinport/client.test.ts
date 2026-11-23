import { describe, expect, it, vi } from "vitest";
import { createPinportApi } from "./client";
import type { PinportRequest } from "./requests";
import batch from "./testdata/batch.json";
import list from "./testdata/list.json";
import port from "./testdata/port.json";
import recommendations from "./testdata/recommendations.json";

const basePath = "/api/v1/ext/pinned-ports";
const portPath = basePath + "/profile%2F1%20%3F";
const id = "profile/1 ?";

function fixture(...responses: unknown[]) {
  type Options = Omit<PinportRequest, "path">;
  const request = vi.fn<(path: string, options: Options) => unknown>(() => responses.shift());
  const api = createPinportApi(async <T>(path: string, options: Options) => request(path, options) as T);
  return { request, api };
}

describe("pinned port client", () => {
  it("lists, gets and recommends using the registered GET paths", async () => {
    const { api, request } = fixture(list, list, port, recommendations, recommendations);

    await expect(api.list()).resolves.toEqual(list);
    await expect(api.list({ status: "active", country: "us", label: "Main Profile", limit: 5, offset: 0 })).resolves.toEqual(list);
    await expect(api.get(id)).resolves.toEqual(port);
    await expect(api.recommendations(id)).resolves.toEqual(recommendations);
    await expect(api.recommendations(id, { force_shared: true, limit: 3 })).resolves.toEqual(recommendations);

    expect(request.mock.calls).toStrictEqual([
      [basePath, { method: "GET" }],
      [basePath + "?status=active&country=us&label=Main+Profile&limit=5&offset=0", { method: "GET" }],
      [portPath, { method: "GET" }],
      [portPath + "/recommendations", { method: "GET" }],
      [portPath + "/recommendations?force_shared=true&limit=3", { method: "GET" }],
    ]);
  });

  it("creates bindings and omits unset fields while preserving zero and false", async () => {
    const { api, request } = fixture(port, port, batch, batch);
    const createBody = { ip: port.ip, port: port.port, label: "Profile", force_shared: false };
    const batchBody = { country: "us", usage: "residential", count: 2, label_prefix: "Work Profile", min_score: 0, native: false };

    await expect(api.create(createBody)).resolves.toEqual(port);
    await expect(api.create({ ip: port.ip, port: undefined, label: "", force_shared: undefined })).resolves.toEqual(port);
    await expect(api.batch(batchBody)).resolves.toEqual(batch);
    await expect(api.batch({ country: "", usage: "", count: 1, label_prefix: "", min_score: undefined, native: undefined })).resolves.toEqual(batch);

    expect(request.mock.calls).toStrictEqual([
      [basePath, { method: "POST", body: createBody }],
      [basePath, { method: "POST", body: { ip: port.ip } }],
      [basePath + "/batch", { method: "POST", body: batchBody }],
      [basePath + "/batch", { method: "POST", body: { country: "", usage: "", count: 1, label_prefix: "" } }],
    ]);
  });

  it("patches, removes and switches bindings with the exact body fields", async () => {
    const { api, request } = fixture(port, port, undefined, port);
    const patchBody = { label: "", enabled: false, force_shared: false };

    await expect(api.patch(id, patchBody)).resolves.toEqual(port);
    await expect(api.patch(id, { enabled: true })).resolves.toEqual(port);
    await expect(api.remove(id)).resolves.toBeUndefined();
    await expect(api.switchIP(id, port.ip)).resolves.toEqual(port);

    expect(request.mock.calls).toStrictEqual([
      [portPath, { method: "PATCH", body: patchBody }],
      [portPath, { method: "PATCH", body: { enabled: true } }],
      [portPath, { method: "DELETE" }],
      [portPath + "/actions/switch", { method: "POST", body: { to_ip: port.ip } }],
    ]);
  });
});
