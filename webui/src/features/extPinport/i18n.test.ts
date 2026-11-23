import { expect, test } from "vitest";
import { buildZhTranslations, EN_TRANSLATIONS } from "../../i18n/translations";
import { EXT_PINPORT_ZH_TO_EN } from "./i18n";

test("includes pinned-port strings in both locales", () => {
  const zh = buildZhTranslations();
  for (const [key, value] of Object.entries(EXT_PINPORT_ZH_TO_EN)) {
    expect(EN_TRANSLATIONS[key], key).toBe(value);
    expect(zh[key], key).toBe(key);
  }
});

test("translates the pinned ports menu label", () => {
  expect(EN_TRANSLATIONS["固定端口"]).toBe("Pinned Ports");
});
