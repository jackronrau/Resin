import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { PINPORT_EXPORT_FORMATS, PINPORT_EXPORT_NOTICE, PINPORT_EXPORT_NOTICE_EN } from "./formats";
import { EXT_PINPORT_ZH_TO_EN } from "./i18n";

describe("pinned port export formats", () => {
  it("contains the same formats registered in export.go", () => {
    const source = readFileSync(new URL("../../../../internal/ext/pinport/export/export.go", import.meta.url), "utf8");
    const registered = [...source.matchAll(/r\.Register\(Format\{"([^"]+)"/g)].map((match) => match[1]);
    const names = PINPORT_EXPORT_FORMATS.map(({ name }) => name);

    expect(names).toEqual(["uri", "hpup", "upahp", "csv", "json", "bitbrowser"]);
    expect([...names].sort()).toEqual(registered.sort());
  });

  it("provides file extensions and bilingual descriptions for all formats", () => {
    expect(PINPORT_EXPORT_FORMATS.map(({ extension }) => extension)).toEqual([
      ".txt", ".txt", ".txt", ".csv", ".json", ".txt",
    ]);
    expect(EXT_PINPORT_ZH_TO_EN[PINPORT_EXPORT_NOTICE]).toBe(PINPORT_EXPORT_NOTICE_EN);
    for (const { name, description, descriptionEn } of PINPORT_EXPORT_FORMATS) {
      expect(description).toContain(PINPORT_EXPORT_NOTICE);
      expect(descriptionEn).toContain(PINPORT_EXPORT_NOTICE_EN);
      expect(EXT_PINPORT_ZH_TO_EN[description]).toBe(descriptionEn);
      expect(descriptionEn).toContain(name === "csv"
        ? "CSV with an empty pass column when the token is empty."
        : "The password is omitted when the token is empty.");
    }
  });
});
