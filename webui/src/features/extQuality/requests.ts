import { buildIpQualityListParams } from "./ipQualityQuery";
import type { IpQualityListQuery } from "./ipQualityQuery";

const basePath = "/api/v1/ext/ip-quality";

export type IpQualityRequest = { method: "GET" | "POST"; path: string };

export const ipQualityRequests = {
  list(query?: IpQualityListQuery | URLSearchParams): IpQualityRequest {
    const params = (query instanceof URLSearchParams ? query : buildIpQualityListParams(query)).toString();
    return { method: "GET", path: params ? `${basePath}?${params}` : basePath };
  },
  stats(): IpQualityRequest {
    return { method: "GET", path: `${basePath}/stats` };
  },
  detail(ip: string): IpQualityRequest {
    return { method: "GET", path: `${basePath}/${encodeURIComponent(ip)}` };
  },
  recheck(ip: string): IpQualityRequest {
    return { method: "POST", path: `${basePath}/${encodeURIComponent(ip)}/actions/recheck` };
  },
};

export function nodesLink(ip: string): string {
  return `/nodes?egress_ip=${encodeURIComponent(ip)}`;
}
