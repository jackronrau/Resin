import { expect, test } from "vitest";
import { buildZhTranslations, EN_TRANSLATIONS } from "../../i18n/translations";
import { EXT_SETTINGS_ZH_TO_EN } from "./i18n";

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
