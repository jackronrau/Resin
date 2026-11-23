import { apiRequest } from "../../lib/api-client";
import type { Config, ConfigPatch } from "./types";

const CONFIG_PATH = "/api/v1/ext/config";

export const extConfigApi = {
  get: (signal?: AbortSignal) => apiRequest<Config>(CONFIG_PATH, { signal }),
  patch: (body: ConfigPatch) => apiRequest<Config>(CONFIG_PATH, { method: "PATCH", body }),
};
