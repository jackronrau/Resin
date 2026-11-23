import type { mapNodeQuality } from "./mapping";

type QualityLabels = Pick<ReturnType<typeof mapNodeQuality>, "usageKey" | "nativeKey">;

export function usageNativeText(
  t: (key: string) => string,
  quality: QualityLabels | null | undefined,
): string {
  if (!quality || quality.usageKey === "未知") return "—";
  const usage = t(quality.usageKey);
  return quality.nativeKey === "未知" ? usage : `${usage} · ${t(quality.nativeKey)}`;
}
