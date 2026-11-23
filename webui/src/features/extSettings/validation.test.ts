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

test.each(["1m", "60s", "15m", "24h"])("accepts failed retry interval %s", (ipquality_failed_retry_interval) => {
  expect(validateForm({ ...configToForm(defaults), ipquality_failed_retry_interval })).toEqual([]);
});

test.each(["59s", "0s", "-1m", "24h1ns", "25h"])("rejects failed retry interval %s", (ipquality_failed_retry_interval) => {
  expect(validateForm({ ...configToForm(defaults), ipquality_failed_retry_interval })).toEqual([
    { field: "ipquality_failed_retry_interval", message: "must be between 1m and 24h" },
  ]);
});

test.each([
  "http://127.0.0.1:4000/checks///", "https://example.test/", "https://[::1]:4000",
  "HTTPS://example.test:65536/a%3Fb%23c", "https://example.test:/a b", "https://example.test/%ff",
  "https://例子.test", "https://[fe80::1%25Ethernet%201]/", "https://user:p@ss@host.test/",
])("accepts service URL %j", (ipquality_service_url) => {
  expect(validateForm({ ...configToForm(defaults), ipquality_service_url })).toEqual([]);
});

test.each([
  "", "/relative", "//example.test", "http:///path", "https:example.test", "ftp://example.test",
  "https://example.test/?", "https://example.test/?q=1", "https://example.test/#", "https://example.test/#fragment",
  "https://:4000", "https://example.test:bad", "https://example.test:1:2", "https://example.test/%xy",
  "https://%65xample.test", "https://example.test\\path", " https://example.test", "https://example.test/\n",
  "https://[127.0.0.1]", "https://[::1", "https://[fe80::1%eth0]", "https://[fe80::1%25]",
  "https://[fe80::1%25zone%00]", "https://user name@example.test",
])("rejects service URL %j", (ipquality_service_url) => {
  expect(validateForm({ ...configToForm(defaults), ipquality_service_url })).toEqual([
    { field: "ipquality_service_url", message: "must be an absolute HTTP or HTTPS URL with a host and without a query or fragment" },
  ]);
});

test.each(["1s", "1000ms", "1.5s", "4m59.999999999s", "5m", "300s"])("accepts service timeout %s", (ipquality_service_timeout) => {
  expect(validateForm({ ...configToForm(defaults), ipquality_service_timeout })).toEqual([]);
});

test.each(["-1s", "0s", "999999999ns", "5m1ns", "6m"])("rejects out-of-range service timeout %s", (ipquality_service_timeout) => {
  expect(validateForm({ ...configToForm(defaults), ipquality_service_timeout })).toEqual([
    { field: "ipquality_service_timeout", message: "must be between 1s and 5m" },
  ]);
});

test("reports unparseable duration fields at their own paths", () => {
  const form = configToForm(defaults);
  form.pinport_egress_probe_interval = "";
  form.ipquality_reconcile_interval = "xyz";
  form.ipquality_failed_retry_interval = "invalid";
  form.ipquality_service_timeout = "1d";
  expect(validateForm(form)).toEqual([
    { field: "pinport_egress_probe_interval", message: "invalid duration" },
    { field: "ipquality_reconcile_interval", message: "invalid duration" },
    { field: "ipquality_failed_retry_interval", message: "invalid duration" },
    { field: "ipquality_service_timeout", message: "invalid duration" },
  ]);
});
