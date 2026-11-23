import { formatDateTime } from "../../lib/time";

export function nsToDate(ns: number): Date | null {
  return ns === 0 ? null : new Date(ns / 1_000_000);
}

export function formatNsTimestamp(ns: number): string | null {
  const date = nsToDate(ns);
  return date ? formatDateTime(date.toISOString()) : null;
}

export function formatScore(score: number): string {
  return String(score);
}

export function formatPercent(ratio: number): string {
  return `${(ratio * 100).toFixed(1)}%`;
}
