import { readFileSync } from "node:fs";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../../lib/api-client";
import { getStoredAuthToken, useAuthStore } from "../auth/auth-store";
import { createPinportExportClient } from "./exportClient";

const path = "/api/v1/ext/pinned-ports/export";
const uri = readFileSync(new URL("./testdata/uri.golden", import.meta.url), "utf8");
const json = readFileSync(new URL("./testdata/json.golden", import.meta.url), "utf8");

function errorResponse(status: number, code: string, message: string): Response {
  return Response.json({ error: { code, message } }, { status });
}

afterEach(() => {
  useAuthStore.getState().clearToken();
  vi.unstubAllEnvs();
});

describe("pinned port export client", () => {
  it("sends the token and selected IDs, then returns the raw body and countries by port", async () => {
    vi.stubEnv("VITE_API_BASE_URL", " https://admin.example.test/base ");
    useAuthStore.getState().setToken("stored-token");
    const contentType = "text/plain; charset=utf-8";
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(new Response(uri, {
      headers: { "Content-Type": contentType, "X-Resin-Export-Countries": "4001=us,4002=ca,4003=,malformed" },
    }));

    await expect(createPinportExportClient(fetcher)("uri", ["a", "b"])).resolves.toEqual({
      body: uri,
      contentType,
      countries: new Map([[4001, "us"], [4002, "ca"], [4003, ""]]),
    });

    expect(fetcher).toHaveBeenCalledOnce();
    const [url, options] = fetcher.mock.calls[0];
    expect(url).toBe("https://admin.example.test/base" + path + "?format=uri&ids=a%2Cb");
    expect(options?.method).toBe("GET");
    expect(new Headers(options?.headers).get("Authorization")).toBe("Bearer stored-token");
  });

  it("omits ids for all ports and returns JSON exports as text", async () => {
    vi.stubEnv("VITE_API_BASE_URL", "");
    const fetcher = vi.fn<typeof fetch>().mockImplementation(async () =>
      new Response(json, { headers: { "Content-Type": "application/json" } }),
    );
    const exportPorts = createPinportExportClient(fetcher);

    for (const ids of [undefined, []]) {
      await expect(exportPorts("json", ids)).resolves.toEqual({
        body: json,
        contentType: "application/json",
        countries: new Map(),
      });
    }
    expect(fetcher.mock.calls.map(([url]) => url)).toEqual([path + "?format=json", path + "?format=json"]);
    expect(new Headers(fetcher.mock.calls[0][1]?.headers).has("Authorization")).toBe(false);
  });

  it.each([
    [401, "UNAUTHORIZED", "invalid token"],
    [400, "INVALID_ARGUMENT", "public_host: must be configured before exporting ports"],
    [404, "NOT_FOUND", 'pinned port not found: "missing"'],
    [422, "UNPROCESSABLE", 'pinned port "a" (4001) has an unrepresentable label field (contains reserved character \':\')'],
  ])("exposes the %i response as an ApiError and clears the current token for 401", async (status, code, message) => {
    useAuthStore.getState().setToken("stored-token");
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(errorResponse(status, code, message));
    const request = createPinportExportClient(fetcher)("hpup");

    await expect(request).rejects.toBeInstanceOf(ApiError);
    await expect(request).rejects.toMatchObject({ status, code, message, body: { error: { code, message } } });
    expect(getStoredAuthToken()).toBe(status === 401 ? "" : "stored-token");
  });

  it("keeps a newer token when a request returns a stale 401", async () => {
    useAuthStore.getState().setToken("old-token");
    const fetcher = vi.fn<typeof fetch>().mockImplementation(async () => {
      useAuthStore.getState().setToken("new-token");
      return errorResponse(401, "UNAUTHORIZED", "invalid token");
    });

    await expect(createPinportExportClient(fetcher)("csv")).rejects.toMatchObject({ status: 401 });
    expect(getStoredAuthToken()).toBe("new-token");
  });

  it.each(["text/plain", "application/json"])("falls back to the HTTP status text for an unreadable %s error", async (contentType) => {
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(new Response("not JSON", {
      status: 502,
      statusText: "Bad Gateway",
      headers: { "Content-Type": contentType },
    }));

    await expect(createPinportExportClient(fetcher)("csv")).rejects.toMatchObject({
      status: 502,
      code: "HTTP_ERROR",
      message: "Bad Gateway",
      body: null,
    });
  });
});
