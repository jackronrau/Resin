import { expect, test } from "vitest";
import defaults from "../../../../internal/ext/extconfig/testdata/default.json";
import i18next from "../../i18n";
import pageSource from "./ExtSettingsPage.tsx?raw";
import { allowlistEntries, configToForm, formToPatch, mapFieldError, parseBackendError } from "./form";
import { EXT_SETTINGS_ZH_TO_EN, SOURCE_LABELS } from "./i18n";

test("maps the snapshot into independently editable form values", () => {
  const snapshot = { ...defaults, pinport_client_allowlist: ["192.0.2.0/24", "2001:db8::/32"] };
  const form = configToForm(snapshot);
  expect(form.pinport_port_start).toBe("20000");
  expect(form.pinport_port_end).toBe("20999");
  expect(form.ipquality_workers).toBe("4");
  expect(form.pinport_client_allowlist).toBe("192.0.2.0/24\n2001:db8::/32");
  expect(formToPatch(form, snapshot)).toEqual({});

  form.ipquality_sources.scamalytics.enabled = false;
  expect(formToPatch(form, snapshot)).toEqual({ ipquality_sources: { scamalytics: { enabled: false } } });
  expect(snapshot.ipquality_sources.scamalytics.enabled).toBe(true);
});

test("patches only changed top-level fields and source keys", () => {
  const form = configToForm(defaults);
  form.public_host = "proxy.example.com";
  form.pinport_port_start = "20001";
  form.ipquality_sources.proxycheck.enabled = false;
  form.ipquality_sources.ip_api.min_interval = "2s";
  expect(formToPatch(form, defaults)).toEqual({
    public_host: "proxy.example.com",
    pinport_port_start: 20001,
    ipquality_sources: { proxycheck: { enabled: false }, ip_api: { min_interval: "2s" } },
  });
});

test("drops blank allowlist lines and keeps the textarea line numbers", () => {
  const form = configToForm(defaults);
  form.pinport_client_allowlist = "\n192.0.2.0/24\r\n   \n2001:db8::/32\n";
  expect(allowlistEntries(form.pinport_client_allowlist)).toEqual([
    { value: "192.0.2.0/24", line: 2 },
    { value: "2001:db8::/32", line: 4 },
  ]);
  const patch = formToPatch(form, defaults);
  expect(patch).toEqual({ pinport_client_allowlist: ["192.0.2.0/24", "2001:db8::/32"] });

  const snapshot = { ...defaults, ...patch, ipquality_sources: defaults.ipquality_sources };
  expect(formToPatch(form, snapshot)).toEqual({});
  expect(formToPatch({ ...form, pinport_client_allowlist: "\n" }, snapshot)).toEqual({ pinport_client_allowlist: [] });
});

test.each([
  ["public_host: must be a bare hostname or IP literal", "public_host", "must be a bare hostname or IP literal"],
  ["ipquality_sources.scamalytics.min_interval: must be at least 10s", "ipquality_sources.scamalytics.min_interval", "must be at least 10s"],
  ["ipquality_sources.rdap.enabled: invalid value: expected boolean", "ipquality_sources.rdap.enabled", "invalid value: expected boolean"],
])("maps backend error %j to its input", (text, field, message) => {
  const parsed = parseBackendError(text);
  expect(parsed).toEqual({ field, message });
  expect(mapFieldError(parsed)).toEqual({ field, message });
});

test("maps pinport_client_allowlist[2] to the textarea and retains the item index", () => {
  const text = "pinport_client_allowlist[2]: must be a CIDR prefix or IP address";
  expect(parseBackendError(text)).toEqual({
    field: "pinport_client_allowlist[2]", message: "must be a CIDR prefix or IP address",
  });
  expect(mapFieldError(parseBackendError(text))).toEqual({
    field: "pinport_client_allowlist", allowlistIndex: 2, message: "must be a CIDR prefix or IP address",
  });
});

test.each([
  "must be a JSON object",
  "ipquality_sources: must be a JSON object",
  "ipquality_sources.unrecognized: unknown source",
])("keeps unmapped backend error %j at form level", (text) => {
  expect(mapFieldError(parseBackendError(text))).toEqual({ field: null, message: text });
});

test("provides English for each page translation key and source name", () => {
  const usedKeys = Array.from(pageSource.matchAll(/\bt\("([^"]+)"/g), ([, key]) => key);
  expect(usedKeys).toContain("扩展设置");
  for (const key of [...usedKeys, ...Object.values(SOURCE_LABELS)]) {
    expect(EXT_SETTINGS_ZH_TO_EN, key).toHaveProperty([key], expect.any(String));
    expect(EXT_SETTINGS_ZH_TO_EN[key as keyof typeof EXT_SETTINGS_ZH_TO_EN]).not.toBe("");
  }
  const t = i18next.getFixedT("en-US");
  expect(t("第 {{line}} 行：{{message}}", { line: 3, message: "Invalid IP" })).toBe("Line 3: Invalid IP");
});
