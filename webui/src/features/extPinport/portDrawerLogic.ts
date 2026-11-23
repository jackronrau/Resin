import type { PinportRecommendationsQuery } from "./query";
import type { Pinport, PinportPatchBody, PinportRecommendation, PinportSwitchEvent } from "./types";
import { validateLabel } from "./validation";

export const INVALID_LABEL_KEY = "备注最多 128 个字符，且不能包含控制字符";
const SHARED_SELECTION_HINT = "需先为本端口开启 force_shared 才能切换到已占用 IP";

export type PortEdit =
  | { field: "enabled"; value: boolean }
  | { field: "force_shared"; value: boolean }
  | { field: "label"; value: string };

export function buildPatchBody(edit: PortEdit): PinportPatchBody | undefined {
  switch (edit.field) {
    case "enabled": return { enabled: edit.value };
    case "force_shared": return { force_shared: edit.value };
    case "label": return validateLabel(edit.value) ? { label: edit.value } : undefined;
  }
}

export function canSelectRecommendation(
  binding: Pick<Pinport, "force_shared">,
  recommendation: Pick<PinportRecommendation, "occupied">,
) {
  if (recommendation.occupied && !binding.force_shared) {
    return { selectable: false, hintKey: SHARED_SELECTION_HINT } as const;
  }
  return { selectable: true, hintKey: undefined } as const;
}

export function recommendationQuery(includeOccupied: boolean): PinportRecommendationsQuery | undefined {
  return includeOccupied ? { force_shared: true } : undefined;
}

export function switchConfirmation(port: number, fromIP: string, toIP: string) {
  return {
    key: "将出口 IP 从 {{fromIP}} 切换为 {{toIP}}？端口号 {{port}} 保持不变。",
    params: { port, fromIP, toIP },
  } as const;
}

export function recommendationMarks({ same_country, same_usage, occupied }: PinportRecommendation) {
  const marks: ("同国家/地区" | "同 IP 类型" | "已占用")[] = [];
  if (same_country) marks.push("同国家/地区");
  if (same_usage) marks.push("同 IP 类型");
  if (occupied) marks.push("已占用");
  return marks;
}

export function sortSwitchHistory(history: readonly PinportSwitchEvent[] | null) {
  return [...(history ?? [])].sort((first, second) => second.at_ns - first.at_ns);
}
