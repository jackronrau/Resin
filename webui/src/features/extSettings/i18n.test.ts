import { expect, test } from "vitest";
import { buildZhTranslations, EN_TRANSLATIONS } from "../../i18n/translations";
import { EXT_SETTINGS_ZH_TO_EN, translateFieldMessage } from "./i18n";

test("includes extension settings strings in both locales", () => {
  const zh = buildZhTranslations();
  for (const [key, value] of Object.entries(EXT_SETTINGS_ZH_TO_EN)) {
    expect(EN_TRANSLATIONS[key], key).toBe(value);
    expect(zh[key], key).toBe(key);
  }
});

test("translates the extension settings menu label", () => {
  expect(EN_TRANSLATIONS["扩展设置"]).toBe("Extension settings");
});

test.each([
  ["检测服务 URL", "Check service URL"],
  ["检测服务超时", "Check service timeout"],
  ["可填 1s 至 5m。", "Enter 1s to 5m."],
  ["失败重试间隔", "Failed retry interval"],
])("translates the IP quality field copy %s", (key, english) => {
  expect(EN_TRANSLATIONS[key]).toBe(english);
  expect(buildZhTranslations()[key]).toBe(key);
});

test.each([
  [
    "must be an absolute HTTP or HTTPS URL with a host and without a query or fragment",
    "必须是包含主机且不含查询参数或片段的 HTTP 或 HTTPS 绝对 URL。",
    "Enter an absolute HTTP or HTTPS URL with a host and no query or fragment.",
  ],
  [
    "must be between 1s and 5m",
    "必须在 1s 到 5m 之间。",
    "Enter a duration between 1s and 5m.",
  ],
  [
    "must be between 1m and 24h",
    "必须在 1m 到 24h 之间。",
    "Enter a duration between 1m and 24h.",
  ],
  [
    "invalid duration",
    "请输入有效的时长，例如 1.5s 或 1h30m。",
    "Enter a valid duration such as 1.5s or 1h30m.",
  ],
])("translates the IP quality validation error %s", (message, chinese, english) => {
  const zh = buildZhTranslations();
  expect(translateFieldMessage((key) => zh[key], message)).toBe(chinese);
  expect(translateFieldMessage((key) => EN_TRANSLATIONS[key], message)).toBe(english);
});
