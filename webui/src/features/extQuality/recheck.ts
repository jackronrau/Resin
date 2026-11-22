import type { createIpQualityApi } from "./client";
import type { IpQualitySummary } from "./types";

export type RecheckBaseline = Pick<IpQualitySummary, "checked_at_ns" | "updated_at_ns">;

type RecheckResult = "accepted" | "not_found" | "error";

export async function runRecheck(api: ReturnType<typeof createIpQualityApi>, ip: string): Promise<RecheckResult> {
  try {
    await api.recheck(ip);
    return "accepted";
  } catch (error) {
    return error !== null && typeof error === "object" && "status" in error && error.status === 404
      ? "not_found"
      : "error";
  }
}

export function isRecheckSettled(baseline: RecheckBaseline, after: RecheckBaseline | undefined): boolean {
  return after !== undefined
    && (after.checked_at_ns !== baseline.checked_at_ns || after.updated_at_ns !== baseline.updated_at_ns);
}
