import { expect, test } from "vitest";
import { formatNsTimestamp } from "./format";

test("returns null for an unset timestamp", () => {
  expect(formatNsTimestamp(0)).toBeNull();
});

test("formats a nanosecond timestamp in UTC", () => {
  expect(formatNsTimestamp(1_234_567_890)).toBe("1970-01-01T00:00:01.234Z");
});
