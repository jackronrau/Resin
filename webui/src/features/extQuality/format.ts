export function formatNsTimestamp(ns: number): string | null {
  return ns === 0 ? null : new Date(ns / 1_000_000).toISOString();
}
