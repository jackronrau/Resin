import { formatNsTimestamp } from "../extQuality/format";

export const PINPORT_EMPTY = "—";

export function formatPinportTimestamp(ns: number | null): string {
  return formatNsTimestamp(ns ?? 0) ?? PINPORT_EMPTY;
}

export function formatPinportText(text: string | undefined): string {
  return text || PINPORT_EMPTY;
}
