import { expect, test } from "vitest";
import { buildZhTranslations, EN_TRANSLATIONS } from "../../i18n/translations";
import { EXT_QUALITY_ZH_TO_EN } from "./i18n";
import { mapIpQualityList, mapIpQualitySummary, mapNodeQuality } from "./mapping";
import list from "./testdata/list.json";
import nodes from "./testdata/nodes.json";
import type { IpQualitySummary, NodeQualityFields, PageResponse } from "./types";

test("includes quality strings in both locales without differing upstream entries", () => {
  const zh = buildZhTranslations();
  // Upstream values take precedence in EN_TRANSLATIONS, so a conflicting key fails here.
  for (const [key, value] of Object.entries(EXT_QUALITY_ZH_TO_EN)) {
    expect(EN_TRANSLATIONS[key], key).toBe(value);
    expect(zh[key], key).toBe(key);
  }
});

test("provides dictionary entries for every label returned by the quality mappers", () => {
  const page = mapIpQualityList(list as PageResponse<IpQualitySummary>);
  const unscoredOk = mapIpQualitySummary({ ...list.items[0], status: "ok", usage: null, score: null });
  const summaryKeys = [...page.items, unscoredOk].flatMap((item) => [item.statusKey, item.usageDisputedKey]);
  const rows = [...page.items, unscoredOk, ...(nodes.items as NodeQualityFields[]).map(mapNodeQuality)];
  const rowKeys = rows.flatMap((row) => [row.scoreDisplay, row.usageKey, row.nativeKey]);

  for (const key of [...summaryKeys, ...rowKeys]) {
    if (typeof key === "string") expect(EXT_QUALITY_ZH_TO_EN).toHaveProperty(key);
  }
});
