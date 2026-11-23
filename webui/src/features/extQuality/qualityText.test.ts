import { expect, it } from "vitest";
import { EN_TRANSLATIONS } from "../../i18n/translations";
import { mapIpQualitySummary, mapNodeQuality } from "./mapping";
import { usageNativeText } from "./qualityText";
import sampleList from "./testdata/list.json";
import type { IpQualitySummary } from "./types";

const t = (key: string) => EN_TRANSLATIONS[key];
const [sample] = sampleList.items as IpQualitySummary[];

it("joins known usage and native labels for both quality mappers", () => {
  expect(usageNativeText(t, mapIpQualitySummary({ ...sample, usage: "residential", is_native: true })))
    .toBe("Residential · Approximate Native");
  expect(usageNativeText(t, mapNodeQuality({ quality_usage: "hosting", quality_native: false })))
    .toBe("Hosting · Approximate Non-Native");
});

it("shows only usage when native is unknown", () => {
  expect(usageNativeText(t, mapNodeQuality({ quality_usage: "mobile", quality_native: null }))).toBe("Mobile");
});

it("shows a dash when usage is unknown", () => {
  expect(usageNativeText(t, mapNodeQuality({ quality_usage: null, quality_native: true }))).toBe("—");
  expect(usageNativeText(t, undefined)).toBe("—");
});
