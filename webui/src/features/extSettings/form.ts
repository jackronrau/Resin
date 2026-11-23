import { SOURCE_NAMES } from "./types";
import type { Config, ConfigPatch, SourceConfig, SourceName } from "./types";

export type FormValues = Omit<Config,
  "pinport_port_start" | "pinport_port_end" | "pinport_client_allowlist" | "ipquality_workers"
> & {
  pinport_port_start: string;
  pinport_port_end: string;
  pinport_client_allowlist: string;
  ipquality_workers: string;
};

const SCALAR_FIELDS = [
  "public_host", "pinport_port_start", "pinport_port_end", "pinport_exclude_from_pool",
  "pinport_egress_probe_interval", "ipquality_workers", "ipquality_reconcile_interval",
] as const;

type ScalarFields = Pick<Config, (typeof SCALAR_FIELDS)[number]>;
export type SourceField = `ipquality_sources.${SourceName}.enabled` | `ipquality_sources.${SourceName}.min_interval`;
export type FormField = keyof ScalarFields | "pinport_client_allowlist" | SourceField;

const FORM_FIELDS = new Set<string>([
  ...SCALAR_FIELDS,
  "pinport_client_allowlist",
  ...SOURCE_NAMES.flatMap((name) => [`ipquality_sources.${name}.enabled`, `ipquality_sources.${name}.min_interval`]),
]);

export type FieldError = { field: string | null; message: string };
export type FormError = { field: FormField | null; message: string; allowlistIndex?: number };

export function allowlistEntries(text: string) {
  return text.split(/\r?\n/)
    .map((value, index) => ({ value, line: index + 1 }))
    .filter(({ value }) => value.trim() !== "");
}

export function configToForm(config: Config): FormValues {
  return {
    ...config,
    pinport_port_start: String(config.pinport_port_start),
    pinport_port_end: String(config.pinport_port_end),
    pinport_client_allowlist: config.pinport_client_allowlist.join("\n"),
    ipquality_workers: String(config.ipquality_workers),
    ipquality_sources: structuredClone(config.ipquality_sources),
  };
}

export function formToPatch(values: FormValues, snapshot: Config): ConfigPatch {
  const scalars: Partial<ScalarFields> = {};
  const next: ScalarFields = {
    ...values,
    pinport_port_start: Number(values.pinport_port_start),
    pinport_port_end: Number(values.pinport_port_end),
    ipquality_workers: Number(values.ipquality_workers),
  };

  function addChangedField<K extends keyof ScalarFields>(field: K) {
    if (next[field] !== snapshot[field]) scalars[field] = next[field];
  }

  SCALAR_FIELDS.forEach(addChangedField);
  const patch: ConfigPatch = { ...scalars };
  const allowlist = allowlistEntries(values.pinport_client_allowlist).map(({ value }) => value);
  if (allowlist.length !== snapshot.pinport_client_allowlist.length
    || allowlist.some((entry, index) => entry !== snapshot.pinport_client_allowlist[index])) {
    patch.pinport_client_allowlist = allowlist;
  }

  for (const name of SOURCE_NAMES) {
    const current = values.ipquality_sources[name];
    const original = snapshot.ipquality_sources[name];
    const sourcePatch: Partial<SourceConfig> = {};
    if (current.enabled !== original.enabled) sourcePatch.enabled = current.enabled;
    if (current.min_interval !== original.min_interval) sourcePatch.min_interval = current.min_interval;
    if (Object.keys(sourcePatch).length) (patch.ipquality_sources ??= {})[name] = sourcePatch;
  }
  return patch;
}

export function parseBackendError(text: string): FieldError {
  const delimiter = text.indexOf(": ");
  if (delimiter <= 0) return { field: null, message: text };
  return { field: text.slice(0, delimiter), message: text.slice(delimiter + 2) };
}

export function mapFieldError({ field, message }: FieldError): FormError {
  if (field && FORM_FIELDS.has(field)) return { field: field as FormField, message };

  const index = field?.match(/^pinport_client_allowlist\[(\d+)\]$/)?.[1];
  if (index !== undefined) {
    return { field: "pinport_client_allowlist", message, allowlistIndex: Number(index) };
  }
  return { field: null, message: field ? `${field}: ${message}` : message };
}
