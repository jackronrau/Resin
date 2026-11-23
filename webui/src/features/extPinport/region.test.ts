import { expect, test } from "vitest";
import { getRegionName } from "../nodes/regions";
import { formatRegion } from "./region";

test("formatRegion displays the flag, uppercase code and localized name", () => {
  expect(formatRegion("kr")).toBe(`🇰🇷 KR (${getRegionName("KR")})`);
});

test("formatRegion displays a dash for an empty region", () => {
  expect(formatRegion("")).toBe("—");
});
