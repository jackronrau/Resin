import { expect, test } from "vitest";
import { parseDuration } from "./duration";

test.each([
  ["1.5s", 1_500_000_000n],
  ["10s", 10_000_000_000n],
  ["1h30m", 5_400_000_000_000n],
  ["24h", 86_400_000_000_000n],
  ["1ns2us3µs4μs5ms", 5_009_001n],
  ["-.5s", -500_000_000n],
  ["+1.s", 1_000_000_000n],
  ["0", 0n],
  ["-0", 0n],
  ["0.9ns0.9ns", 0n],
  ["9223372036854775807ns", 9223372036854775807n],
  ["-2562047h47m16.854775808s", -9223372036854775808n],
])("parses %s in nanoseconds", (input, expected) => {
  expect(parseDuration(input)).toBe(expected);
});

test.each([
  "", "abc", "1", "00", "1d", "1e3s", ".s", "1s 2ms", "1s-2ms", "1s\n",
  "9223372036854775808ns", "-9223372036854775809ns", "9223372036854775807ns2ns",
])("rejects invalid duration %j", (input) => {
  expect(() => parseDuration(input)).toThrow("invalid duration");
});
