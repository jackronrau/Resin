export type Config = {
  public_host: string;
  pinport_port_start: number;
  pinport_port_end: number;
  pinport_exclude_from_pool: boolean;
  pinport_egress_probe_interval: string;
  pinport_client_allowlist: string[];
  ipquality_workers: number;
  ipquality_service_url: string;
  ipquality_service_timeout: string;
  ipquality_reconcile_interval: string;
  ipquality_failed_retry_interval: string;
};

export type ConfigPatch = Partial<Config>;
