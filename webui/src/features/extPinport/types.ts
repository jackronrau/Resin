export type PinportStatus = "active" | "degraded" | "down" | "disabled";

export type PinportQuality = {
  score: number | null;
  usage: string | null;
  native: boolean | null;
};

export type PinportSwitchEvent = {
  from_ip: string;
  to_ip: string;
  at_ns: number;
};

export type Pinport = {
  id: string;
  port: number;
  ip: string;
  label: string;
  force_shared: boolean;
  enabled: boolean;
  preferred_node_hash: string;
  created_at_ns: number;
  updated_at_ns: number;
  last_switched_at_ns: number | null;
  switch_history: PinportSwitchEvent[];
  status: PinportStatus;
  healthy_nodes: number;
  active_connections: number;
  bytes_up: number;
  bytes_down: number;
  listen_error?: string;
  country: string;
  quality: PinportQuality | null;
};

export type PinportRecommendation = {
  ip: string;
  country: string;
  healthy_nodes: number;
  occupied: boolean;
  same_country: boolean;
  same_usage: boolean;
  quality: PinportQuality | null;
};

export type PinportCreateBody = {
  ip: string;
  port?: number;
  label?: string;
  force_shared?: boolean;
};

export type PinportBatchBody = {
  country: string;
  usage: string;
  min_score?: number;
  native?: boolean;
  count: number;
  label_prefix: string;
};

export type PinportPatchBody = {
  label?: string;
  enabled?: boolean;
  force_shared?: boolean;
};

export type PinportSwitchBody = { to_ip: string };
export type ItemsResponse<T> = { items: T[] };

export type { PageResponse } from "../extQuality/types";
