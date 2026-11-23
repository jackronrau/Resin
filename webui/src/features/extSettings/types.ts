export const SOURCE_NAMES = [
  "proxycheck", "scamalytics", "stopforumspam", "dnsbl", "ip_api", "ip2location", "rdap",
] as const;

export type SourceName = (typeof SOURCE_NAMES)[number];

export type SourceConfig = {
  enabled: boolean;
  min_interval: string;
};

export type Config = {
  public_host: string;
  pinport_port_start: number;
  pinport_port_end: number;
  pinport_exclude_from_pool: boolean;
  pinport_egress_probe_interval: string;
  pinport_client_allowlist: string[];
  ipquality_workers: number;
  ipquality_sources: Record<SourceName, SourceConfig>;
  ipquality_reconcile_interval: string;
};

export type ConfigPatch = Partial<Omit<Config, "ipquality_sources">> & {
  ipquality_sources?: Partial<Record<SourceName, Partial<SourceConfig>>>;
};
