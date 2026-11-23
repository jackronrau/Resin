import { HOUR, parseDuration, SECOND } from "./duration";
import { allowlistEntries } from "./form";
import type { FieldError, FormValues } from "./form";

function isIPv4(value: string): boolean {
  const octets = value.split(".");
  return octets.length === 4 && octets.every(
    (octet) => /^(0|[1-9][0-9]{0,2})$/.test(octet) && Number(octet) <= 255,
  );
}

function ipBitLength(value: string): number {
  if (isIPv4(value)) return 32;
  if (!value.includes(":")) return 0;

  const halves = value.split("::");
  if (halves.length > 2) return 0;
  const groups = halves.flatMap((half) => half === "" ? [] : half.split(":"));
  const tail = groups.at(-1);
  let count = groups.length;
  if (tail?.includes(".")) {
    if (!value.endsWith(tail) || !isIPv4(tail)) return 0;
    groups.pop();
    count++;
  }
  if (!groups.every((group) => /^[0-9a-fA-F]{1,4}$/.test(group))) return 0;
  return (halves.length === 2 ? count < 8 : count === 8) ? 128 : 0;
}

function isAllowlistEntry(value: string): boolean {
  const slash = value.lastIndexOf("/");
  if (slash === -1) return ipBitLength(value) > 0;
  const width = ipBitLength(value.slice(0, slash));
  const bits = value.slice(slash + 1);
  return width > 0 && /^(0|[1-9][0-9]{0,2})$/.test(bits) && Number(bits) <= width;
}

function validHost(host: string): boolean {
  if (ipBitLength(host)) return true;
  const hostname = host.replace(/\.$/, "");
  return hostname.length <= 253 && hostname.split(".").every(
    (label) => /^[a-zA-Z0-9-]{1,63}$/.test(label) && !label.startsWith("-") && !label.endsWith("-"),
  );
}

// Match Go's net/url authority rules. The browser URL parser rewrites some
// inputs and applies different rules to hosts, ports, and IPv6 zones.
const INVALID_URL_HOST_CHARACTER = /[^a-zA-Z0-9!"$&'()*+,\-.:;<=>%[\]_~\u0080-\uFFFF]/;
const OPTIONAL_URL_PORT = /^(?::[0-9]*)?$/;

function validServiceURL(value: string): boolean {
  if (/[^\x20-\x7e\u0080-\uFFFF]|[?#]|%(?![0-9a-fA-F]{2})/.test(value)) return false;
  const authority = /^https?:\/\/([^/]*)/i.exec(value)?.[1];
  if (!authority) return false;

  const userEnd = authority.lastIndexOf("@");
  if (userEnd !== -1 && /[^a-zA-Z0-9.!$&'()*+,\-:;=%@_~]/.test(authority.slice(0, userEnd))) return false;
  const host = authority.slice(userEnd + 1);
  if (INVALID_URL_HOST_CHARACTER.test(host) || host.lastIndexOf("[") > 0) return false;

  if (host.startsWith("[")) {
    const end = host.lastIndexOf("]");
    if (end === -1 || !OPTIONAL_URL_PORT.test(host.slice(end + 1))) return false;

    const literal = host.slice(1, end);
    const zoneStart = literal.indexOf("%25");
    if (zoneStart === -1) return ipBitLength(literal) === 128;
    const zone = literal.slice(zoneStart + 3);
    if (!zone || ipBitLength(literal.slice(0, zoneStart)) !== 128) return false;

    for (const [escape] of zone.matchAll(/%[0-9a-fA-F]{2}/g)) {
      const decoded = String.fromCharCode(Number.parseInt(escape.slice(1), 16));
      if (decoded !== " " && INVALID_URL_HOST_CHARACTER.test(decoded)) return false;
    }
    return true;
  }

  const portStart = host.indexOf(":");
  return host !== "" && portStart !== 0
    && (portStart === -1 || OPTIONAL_URL_PORT.test(host.slice(portStart)))
    && !/%(?!25|[89a-fA-F])/.test(host);
}

export function validateForm(values: FormValues): FieldError[] {
  const errors: FieldError[] = [];
  const add = (field: string, message: string) => errors.push({ field, message });

  function integer(field: "pinport_port_start" | "pinport_port_end" | "ipquality_workers", max: number) {
    const value = Number(values[field]);
    if (Number.isInteger(value) && value >= 1 && value <= max) return value;
    add(field, `must be between 1 and ${max}`);
  }

  function duration(field: string, value: string, check: (ns: bigint) => string | undefined) {
    let ns;
    try {
      ns = parseDuration(value);
    } catch {
      add(field, "invalid duration");
      return;
    }
    const message = check(ns);
    if (message) add(field, message);
  }

  allowlistEntries(values.pinport_client_allowlist).forEach(({ value }, index) => {
    if (!isAllowlistEntry(value)) add(`pinport_client_allowlist[${index}]`, "must be a CIDR prefix or IP address");
  });
  if (values.public_host !== "" && !validHost(values.public_host)) {
    add("public_host", "must be a bare hostname or IP literal");
  }
  const start = integer("pinport_port_start", 65535);
  const end = integer("pinport_port_end", 65535);
  if (start !== undefined && end !== undefined && start > end) {
    add("pinport_port_end", "must be greater than or equal to pinport_port_start");
  }
  duration("pinport_egress_probe_interval", values.pinport_egress_probe_interval, (ns) => (
    ns < 10n * SECOND || ns > 24n * HOUR ? "must be between 10s and 24h" : undefined
  ));
  integer("ipquality_workers", 64);
  duration("ipquality_reconcile_interval", values.ipquality_reconcile_interval, (ns) => (
    ns <= 0n ? "must be greater than 0s" : undefined
  ));
  duration("ipquality_failed_retry_interval", values.ipquality_failed_retry_interval, (ns) => (
    ns < 60n * SECOND || ns > 24n * HOUR ? "must be between 1m and 24h" : undefined
  ));

  if (!validServiceURL(values.ipquality_service_url)) {
    add("ipquality_service_url", "must be an absolute HTTP or HTTPS URL with a host and without a query or fragment");
  }
  duration("ipquality_service_timeout", values.ipquality_service_timeout, (ns) => (
    ns < SECOND || ns > 300n * SECOND ? "must be between 1s and 5m" : undefined
  ));
  return errors;
}
