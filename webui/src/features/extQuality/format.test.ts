import { expect, test } from "vitest";
import { formatNsTimestamp, formatPercent, formatScore, nsToDate } from "./format";

test("returns null for an unset timestamp", () => {
  expect(nsToDate(0)).toBeNull();
  expect(formatNsTimestamp(0)).toBeNull();
});

test("formats a nanosecond timestamp in UTC", () => {
  expect(nsToDate(1_234_567_890)).toEqual(new Date("1970-01-01T00:00:01.234Z"));
  expect(formatNsTimestamp(1_234_567_890)).toBe("1970-01-01T00:00:01.234Z");
});

test("formats scores and percentage ratios including zero", () => {
  expect(formatScore(0)).toBe("0");
  expect(formatScore(88)).toBe("88");
  expect(formatPercent(0)).toBe("0.0%");
  expect(formatPercent(0.8766)).toBe("87.7%");
  expect(formatPercent(1)).toBe("100.0%");
});
