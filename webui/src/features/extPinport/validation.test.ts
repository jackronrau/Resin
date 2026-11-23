import { describe, expect, it } from "vitest";
import {
  validateBatchLabelPrefix,
  validateCount,
  validateIPv4,
  validateLabel,
  validateMinScore,
  validatePort,
} from "./validation";

describe("pinned port validation", () => {
  it("counts Unicode code points in labels and rejects control characters", () => {
    expect(validateLabel("")).toBe(true);
    expect(validateLabel(" Main Profile ")).toBe(true);
    expect(validateLabel("🚀".repeat(128))).toBe(true);
    expect(validateLabel("🚀".repeat(129))).toBe(false);
    for (const control of ["\n", "\u0000", "\u007f", "\u0085"]) {
      expect(validateLabel("bad" + control + "label")).toBe(false);
    }
  });

  it("validates the longest numbered batch label in runes", () => {
    expect(validateBatchLabelPrefix("🚀".repeat(127), 1)).toBe(false);
    expect(validateBatchLabelPrefix("🚀".repeat(126), 9)).toBe(true);
    expect(validateBatchLabelPrefix("🚀".repeat(126), 10)).toBe(false);
    expect(validateBatchLabelPrefix("🚀".repeat(125), 10)).toBe(true);
    expect(validateBatchLabelPrefix("🚀".repeat(125), 100)).toBe(false);
    expect(validateBatchLabelPrefix("", 100)).toBe(true);
    expect(validateBatchLabelPrefix("bad\u0085prefix", 1)).toBe(false);
  });

  it("accepts canonical dotted-decimal IPv4 addresses for ip and to_ip", () => {
    for (const ip of ["0.0.0.0", "192.0.2.1", "255.255.255.255"]) {
      expect(validateIPv4(ip)).toBe(true);
    }
    for (const ip of [
      "", "192.0.2", "192.0.2.256", "192.0.2.01", "192.0.2.-1", "192.0.2.+1", "192.0.2.1\n",
      " 192.0.2.1", "192.0.2.1:4000", "192.0.2.1/24", "::ffff:192.0.2.1", "2001:db8::1",
    ]) {
      expect(validateIPv4(ip)).toBe(false);
    }
  });

  it("checks the optional port and score and the required count against inclusive integer ranges", () => {
    expect(validatePort()).toBe(true);
    expect(validatePort(1)).toBe(true);
    expect(validatePort(65535)).toBe(true);
    expect(validatePort(0)).toBe(false);
    expect(validatePort(65536)).toBe(false);
    expect(validatePort(1.5)).toBe(false);

    expect(validateCount(1)).toBe(true);
    expect(validateCount(100)).toBe(true);
    expect(validateCount(0)).toBe(false);
    expect(validateCount(101)).toBe(false);
    expect(validateCount(2.5)).toBe(false);

    expect(validateMinScore()).toBe(true);
    expect(validateMinScore(0)).toBe(true);
    expect(validateMinScore(100)).toBe(true);
    expect(validateMinScore(-1)).toBe(false);
    expect(validateMinScore(101)).toBe(false);
    expect(validateMinScore(50.5)).toBe(false);
    expect(validateMinScore(NaN)).toBe(false);
  });
});
