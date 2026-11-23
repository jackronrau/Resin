import { afterEach, expect, test } from "vitest";
import { getCurrentLocale, setCurrentLocale } from "../../i18n/locale";
import { formatDateTime } from "../../lib/time";
import { formatNsTimestamp, formatPercent, formatScore, nsToDate } from "./format";

const initialLocale = getCurrentLocale();
afterEach(() => setCurrentLocale(initialLocale));

test("returns null for an unset timestamp", () => {
  expect(nsToDate(0)).toBeNull();
  expect(formatNsTimestamp(0)).toBeNull();
});

test("converts nanoseconds to a date with millisecond precision", () => {
  expect(nsToDate(1_234_567_890)).toEqual(new Date("1970-01-01T00:00:01.234Z"));
});

test.each(["zh-CN", "en-US"] as const)("formats the check time like other local timestamps in %s", (locale) => {
  setCurrentLocale(locale);
  expect(formatNsTimestamp(1_795_356_115_230_000_000)).toBe(formatDateTime("2026-11-22T14:01:55.230Z"));
});

test("formats scores and percentage ratios including zero", () => {
  expect(formatScore(0)).toBe("0");
  expect(formatScore(88)).toBe("88");
  expect(formatPercent(0)).toBe("0.0%");
  expect(formatPercent(0.8766)).toBe("87.7%");
  expect(formatPercent(1)).toBe("100.0%");
});
