import type { PinportListQuery, PinportRecommendationsQuery } from "./query";
import { pinportRequests } from "./requests";
import type { PinportRequest } from "./requests";
import type {
  ItemsResponse,
  PageResponse,
  Pinport,
  PinportBatchBody,
  PinportCreateBody,
  PinportPatchBody,
  PinportRecommendation,
} from "./types";

type Request = <T>(path: string, options: Omit<PinportRequest, "path">) => Promise<T>;

export function createPinportApi(request: Request) {
  function send<T>({ path, ...options }: PinportRequest): Promise<T> {
    return request<T>(path, options);
  }

  return {
    list: (query?: PinportListQuery) => send<PageResponse<Pinport>>(pinportRequests.list(query)),
    get: (id: string) => send<Pinport>(pinportRequests.get(id)),
    create: (body: PinportCreateBody) => send<Pinport>(pinportRequests.create(body)),
    batch: (body: PinportBatchBody) => send<ItemsResponse<Pinport>>(pinportRequests.batch(body)),
    patch: (id: string, body: PinportPatchBody) => send<Pinport>(pinportRequests.patch(id, body)),
    remove: (id: string) => send<void>(pinportRequests.remove(id)),
    recommendations: (id: string, query?: PinportRecommendationsQuery) =>
      send<ItemsResponse<PinportRecommendation>>(pinportRequests.recommendations(id, query)),
    switchIP: (id: string, toIP: string) => send<Pinport>(pinportRequests.switchIP(id, toIP)),
  };
}
