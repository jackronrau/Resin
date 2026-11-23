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

test("translates native IP wording and the check detail and service labels", () => {
  const zh = buildZhTranslations();
  const labels = {
    "原生 IP": "Native IP",
    "原生": "Native",
    "非原生": "Non-Native",
    "检测摘要": "Check Summary",
    "风险分": "Risk Score",
    "风险等级": "Risk Level",
    "信任分": "Trust Score",
    "判定": "Verdict",
    "检测来源": "Check Sources",
    "结果": "Result",
    "成功": "Success",
    "失败": "Failed",
    "HTTP 状态": "HTTP Status",
    "耗时": "Latency",
    "访问方式": "Via",
    "错误": "Error",
    "原始检测数据": "Raw Check Data",
    "检测服务": "Check Service",
    "服务正常": "Healthy",
    "部分失败": "Degraded",
    "服务异常": "Unhealthy",
  };
  for (const [key, value] of Object.entries(labels)) {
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
