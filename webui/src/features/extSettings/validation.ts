import { HOUR, parseDuration, SECOND } from "./duration";
import { allowlistEntries } from "./form";
import type { FieldError, FormValues } from "./form";
import { SOURCE_NAMES } from "./types";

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

  const names = new Set<string>(SOURCE_NAMES);
  for (const name of Object.keys(values.ipquality_sources).sort()) {
    const field = `ipquality_sources.${name}`;
    if (!names.has(name)) {
      add(field, "unknown source");
      continue;
    }
    const source = values.ipquality_sources[name as keyof FormValues["ipquality_sources"]];
    duration(`${field}.min_interval`, source.min_interval, (ns) => {
      if (ns < 0n || ns > HOUR) return "must be between 0s and 1h";
      if (name === "scamalytics" && ns < 10n * SECOND) return "must be at least 10s";
    });
  }
  return errors;
}
