import { expect, test } from "vitest";
import defaults from "../../../../internal/ext/extconfig/testdata/default.json";
import { configToForm } from "./form";
import { validateForm } from "./validation";

test("accepts the backend defaults", () => {
  expect(validateForm(configToForm(defaults))).toEqual([]);
});

test.each([
  "", "localhost", "Proxy-1.example.com.", "192.0.2.1", "2001:db8::1", "::ffff:192.0.2.1",
  ["a".repeat(63), "b".repeat(63), "c".repeat(63), "d".repeat(61)].join(".") + ".",
])("accepts public host %j", (public_host) => {
  expect(validateForm({ ...configToForm(defaults), public_host })).toEqual([]);
});

test.each([
  "https://example.com", "example.com/path", "example.com:80", "192.0.2.1:80",
  "[2001:db8::1]:80", "[2001:db8::1]", "fe80::1%eth0", " example.com", "example.com\n",
  "exa_mple.com", "例子.com", "example..com", "-example.com", "example-.com", "example.com..",
  "a".repeat(64), Array(4).fill("a".repeat(63)).join("."),
])("rejects public host %j", (public_host) => {
  expect(validateForm({ ...configToForm(defaults), public_host })).toEqual([
    { field: "public_host", message: "must be a bare hostname or IP literal" },
  ]);
});

test.each(["1", "65535"])("accepts equal port bounds of %s", (port) => {
  expect(validateForm({ ...configToForm(defaults), pinport_port_start: port, pinport_port_end: port })).toEqual([]);
});

test.each([
  ["0", "65535", "pinport_port_start"],
  ["65536", "65535", "pinport_port_start"],
  ["1", "0", "pinport_port_end"],
  ["1", "65536", "pinport_port_end"],
  ["", "65535", "pinport_port_start"],
  ["1", "1.5", "pinport_port_end"],
])("rejects out-of-range or non-integer port bounds %s–%s", (pinport_port_start, pinport_port_end, field) => {
  expect(validateForm({ ...configToForm(defaults), pinport_port_start, pinport_port_end })).toEqual([
    { field, message: "must be between 1 and 65535" },
  ]);
});

test("assigns a reversed port range to the end port", () => {
  expect(validateForm({ ...configToForm(defaults), pinport_port_start: "3", pinport_port_end: "2" })).toEqual([
    { field: "pinport_port_end", message: "must be greater than or equal to pinport_port_start" },
  ]);
});

test.each(["10s", "24h"])("accepts egress probe interval %s", (pinport_egress_probe_interval) => {
  expect(validateForm({ ...configToForm(defaults), pinport_egress_probe_interval })).toEqual([]);
});

test.each(["9s", "1.5s", "24h1s", "9.999999999s", "24h1ns"])("rejects egress probe interval %s", (pinport_egress_probe_interval) => {
  expect(validateForm({ ...configToForm(defaults), pinport_egress_probe_interval })).toEqual([
    { field: "pinport_egress_probe_interval", message: "must be between 10s and 24h" },
  ]);
});

test("accepts IPv4 and IPv6 hosts and prefixes on separate lines", () => {
  const pinport_client_allowlist = [
    "192.0.2.7", "192.0.2.19/24", "", "0.0.0.0/0", "2001:0DB8::1", "2001:db8:1::42/48",
    "::/0", "2001:db8:0:0:0:0:0:1/128", "::ffff:192.0.2.1/120", "",
  ].join("\r\n");
  expect(validateForm({ ...configToForm(defaults), pinport_client_allowlist })).toEqual([]);
});

test.each([
  "localhost", "192.0.2.1/33", "192.0.02.1", "192.0.2.1/024", "192.0.2.1/+24", "192.0.2.1/",
  "192.0.2.1/24/0", "2001:db8::1/129", "fe80::1%eth0", "fe80::%eth0/64", "[fe80::1]",
  "2001:db8:::1", "2001::db8::1", "2001:db8:0:0:0:0:0:1::", "192.0.2.1::", " 192.0.2.1",
])("rejects allowlist entry %j at its index in the PATCH", (entry) => {
  expect(validateForm({
    ...configToForm(defaults), pinport_client_allowlist: `192.0.2.1\n\n2001:db8::1\n${entry}`,
  })).toEqual([{ field: "pinport_client_allowlist[2]", message: "must be a CIDR prefix or IP address" }]);
});

test.each(["1", "64"])("accepts %s quality workers", (ipquality_workers) => {
  expect(validateForm({ ...configToForm(defaults), ipquality_workers })).toEqual([]);
});

test.each(["0", "65", "4.5", ""])("rejects worker count %j", (ipquality_workers) => {
  expect(validateForm({ ...configToForm(defaults), ipquality_workers })).toEqual([
    { field: "ipquality_workers", message: "must be between 1 and 64" },
  ]);
});

test.each(["1ns", "25h"])("accepts positive reconcile interval %s", (ipquality_reconcile_interval) => {
  expect(validateForm({ ...configToForm(defaults), ipquality_reconcile_interval })).toEqual([]);
});

test.each(["-1ns", "0s"])("rejects nonpositive reconcile interval %s", (ipquality_reconcile_interval) => {
  expect(validateForm({ ...configToForm(defaults), ipquality_reconcile_interval })).toEqual([
    { field: "ipquality_reconcile_interval", message: "must be greater than 0s" },
  ]);
});

test.each(["0", "1.5s", "1h"])("accepts IP-API minimum interval %s", (min_interval) => {
  const form = configToForm(defaults);
  form.ipquality_sources.ip_api.min_interval = min_interval;
  expect(validateForm(form)).toEqual([]);
});

test.each(["-1ns", "1h1ns"])("rejects IP-API minimum interval %s", (min_interval) => {
  const form = configToForm(defaults);
  form.ipquality_sources.ip_api.min_interval = min_interval;
  expect(validateForm(form)).toEqual([
    { field: "ipquality_sources.ip_api.min_interval", message: "must be between 0s and 1h" },
  ]);
});

test("requires a minimum of 10s for Scamalytics even when disabled", () => {
  const form = configToForm(defaults);
  form.ipquality_sources.scamalytics = { enabled: false, min_interval: "9s" };
  expect(validateForm(form)).toEqual([
    { field: "ipquality_sources.scamalytics.min_interval", message: "must be at least 10s" },
  ]);
});

test("rejects unknown sources with the backend's source path", () => {
  const form = configToForm(defaults);
  const ipquality_sources = { ...form.ipquality_sources, unknown: { enabled: true, min_interval: "0s" } };
  expect(validateForm({ ...form, ipquality_sources })).toEqual([
    { field: "ipquality_sources.unknown", message: "unknown source" },
  ]);
});

test("reports unparseable duration fields at their own paths", () => {
  const form = configToForm(defaults);
  form.pinport_egress_probe_interval = "";
  form.ipquality_reconcile_interval = "xyz";
  form.ipquality_sources.proxycheck.min_interval = "1d";
  expect(validateForm(form)).toEqual([
    { field: "pinport_egress_probe_interval", message: "invalid duration" },
    { field: "ipquality_reconcile_interval", message: "invalid duration" },
    { field: "ipquality_sources.proxycheck.min_interval", message: "invalid duration" },
  ]);
});
