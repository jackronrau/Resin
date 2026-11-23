import { ApiError } from "../../lib/api-client";
import type { ApiErrorBody } from "../../lib/api-client";
import { getStoredAuthToken, useAuthStore } from "../auth/auth-store";
import type { PinportExportFormat } from "./formats";
import { pinportRequests } from "./requests";

export type PinportExport = {
  body: string;
  contentType: string;
  countries: Map<number, string>;
};

function parseCountries(header: string | null): Map<number, string> {
  const countries = new Map<number, string>();
  if (!header) return countries;

  for (const entry of header.split(",")) {
    const match = /^([0-9]+)=([a-z]{2})?$/i.exec(entry.trim());
    if (match) countries.set(Number(match[1]), match[2] ?? "");
  }
  return countries;
}

async function readApiError(response: Response, contentType: string): Promise<ApiError> {
  let parsed: ApiErrorBody | null = null;
  if (contentType.includes("application/json")) {
    try {
      parsed = (await response.json()) as ApiErrorBody;
    } catch {
      parsed = null;
    }
  }
  const code = parsed?.error?.code ?? "HTTP_ERROR";
  const message = parsed?.error?.message ?? response.statusText;
  return new ApiError(response.status, code, message, parsed);
}

export function createPinportExportClient(fetcher: typeof fetch = (url, options) => window.fetch(url, options)) {
  return async function exportPinnedPorts(format: PinportExportFormat, ids?: readonly string[]): Promise<PinportExport> {
    const { path, method } = pinportRequests.export(format, ids);
    const baseURL = import.meta.env.VITE_API_BASE_URL?.trim() ?? "";
    const token = getStoredAuthToken();
    const headers = new Headers();
    if (token) headers.set("Authorization", "Bearer " + token);

    const response = await fetcher(baseURL + path, { method, headers });
    const contentType = response.headers.get("Content-Type") ?? "";
    if (!response.ok) {
      if (response.status === 401 && token && getStoredAuthToken() === token) {
        useAuthStore.getState().clearToken();
      }
      throw await readApiError(response, contentType);
    }

    return {
      body: await response.text(),
      contentType,
      countries: parseCountries(response.headers.get("X-Resin-Export-Countries")),
    };
  };
}

export const exportPinnedPorts = createPinportExportClient();
