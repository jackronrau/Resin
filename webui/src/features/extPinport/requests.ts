import type { PinportExportFormat } from "./formats";
import { buildPinportListParams, buildPinportRecommendationsParams } from "./query";
import type { PinportListQuery, PinportRecommendationsQuery } from "./query";
import type { PinportBatchBody, PinportCreateBody, PinportPatchBody, PinportSwitchBody } from "./types";

const basePath = "/api/v1/ext/pinned-ports";

export type PinportRequest = { path: string } & (
  | { method: "GET" | "DELETE"; body?: never }
  | { method: "POST"; body: PinportCreateBody | PinportBatchBody | PinportSwitchBody }
  | { method: "PATCH"; body: PinportPatchBody }
);

function portPath(id: string): string {
  return `${basePath}/${encodeURIComponent(id)}`;
}

function withQuery(path: string, params: URLSearchParams): string {
  const query = params.toString();
  return query ? `${path}?${query}` : path;
}

export const pinportRequests = {
  list(query?: PinportListQuery): PinportRequest {
    return { method: "GET", path: withQuery(basePath, buildPinportListParams(query)) };
  },
  get(id: string): PinportRequest {
    return { method: "GET", path: portPath(id) };
  },
  create({ ip, port, label, force_shared }: PinportCreateBody): PinportRequest {
    const body: PinportCreateBody = { ip };
    if (port !== undefined) body.port = port;
    if (label) body.label = label;
    if (force_shared !== undefined) body.force_shared = force_shared;
    return { method: "POST", path: basePath, body };
  },
  batch({ country, usage, min_score, native, count, label_prefix }: PinportBatchBody): PinportRequest {
    const body: PinportBatchBody = { country, usage, count, label_prefix };
    if (min_score !== undefined) body.min_score = min_score;
    if (native !== undefined) body.native = native;
    return { method: "POST", path: `${basePath}/batch`, body };
  },
  patch(id: string, { label, enabled, force_shared }: PinportPatchBody): PinportRequest {
    const body: PinportPatchBody = {};
    if (label !== undefined) body.label = label;
    if (enabled !== undefined) body.enabled = enabled;
    if (force_shared !== undefined) body.force_shared = force_shared;
    return { method: "PATCH", path: portPath(id), body };
  },
  remove(id: string): PinportRequest {
    return { method: "DELETE", path: portPath(id) };
  },
  recommendations(id: string, query?: PinportRecommendationsQuery): PinportRequest {
    const path = withQuery(`${portPath(id)}/recommendations`, buildPinportRecommendationsParams(query));
    return { method: "GET", path };
  },
  switchIP(id: string, toIP: string): PinportRequest {
    return { method: "POST", path: `${portPath(id)}/actions/switch`, body: { to_ip: toIP } };
  },
  export(format: PinportExportFormat, ids?: readonly string[]): PinportRequest {
    const params = new URLSearchParams({ format });
    if (ids?.length) params.set("ids", ids.join(","));
    return { method: "GET", path: withQuery(`${basePath}/export`, params) };
  },
};
