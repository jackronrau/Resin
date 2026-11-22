import type { IpQualityListQuery } from "./ipQualityQuery";
import { ipQualityRequests } from "./requests";
import type { IpQualityRequest } from "./requests";
import type { IpQualityDetail, IpQualityStats, IpQualitySummary, PageResponse } from "./types";

type Request = <T>(path: string, options: { method: IpQualityRequest["method"] }) => Promise<T>;

export function createIpQualityApi(request: Request) {
  function send<T>({ path, method }: IpQualityRequest): Promise<T> {
    return request<T>(path, { method });
  }

  return {
    list: (query?: IpQualityListQuery | URLSearchParams) => send<PageResponse<IpQualitySummary>>(ipQualityRequests.list(query)),
    stats: () => send<IpQualityStats>(ipQualityRequests.stats()),
    detail: (ip: string) => send<IpQualityDetail>(ipQualityRequests.detail(ip)),
    recheck: (ip: string) => send<void>(ipQualityRequests.recheck(ip)),
  };
}
