import { formatBytes } from "../../lib/bytes";
import { mapNodeQuality } from "../extQuality/mapping";
import { QUALITY_USAGES } from "../extQuality/types";
import { formatPinportText, formatPinportTimestamp } from "./format";
import { sortSwitchHistory } from "./portDrawerLogic";
import type { ItemsResponse, PageResponse, Pinport, PinportQuality, PinportRecommendation, PinportStatus } from "./types";

export const PINPORT_STATUS_BADGES = {
  active: { statusVariant: "success", statusKey: "端口运行中" },
  degraded: { statusVariant: "warning", statusKey: "已降级" },
  down: { statusVariant: "danger", statusKey: "不可用" },
  disabled: { statusVariant: "muted", statusKey: "已禁用" },
} as const satisfies Record<PinportStatus, { statusVariant: string; statusKey: string }>;

function mapQuality(quality: PinportQuality | null) {
  return mapNodeQuality({
    quality_score: quality?.score ?? null,
    quality_usage: QUALITY_USAGES.find((usage) => usage === quality?.usage) ?? null,
    quality_native: quality?.native ?? null,
  });
}

export function mapPinport(port: Omit<Pinport, "listen_error"> & { listen_error?: string | null }) {
  const bytesUp = formatBytes(port.bytes_up);
  const bytesDown = formatBytes(port.bytes_down);

  return {
    id: port.id,
    port: port.port,
    ip: port.ip,
    label: formatPinportText(port.label),
    forceShared: port.force_shared,
    enabled: port.enabled,
    preferredNodeHash: formatPinportText(port.preferred_node_hash),
    createdAt: formatPinportTimestamp(port.created_at_ns),
    updatedAt: formatPinportTimestamp(port.updated_at_ns),
    lastSwitchedAt: formatPinportTimestamp(port.last_switched_at_ns),
    switchHistory: sortSwitchHistory(port.switch_history).map(({ from_ip, to_ip, at_ns }) => ({
      fromIP: from_ip,
      toIP: to_ip,
      at: formatPinportTimestamp(at_ns),
    })),
    status: port.status,
    ...PINPORT_STATUS_BADGES[port.status],
    isDown: port.status === "down",
    healthyNodes: port.healthy_nodes,
    activeConnections: port.active_connections,
    bytesUp,
    bytesDown,
    traffic: `↑${bytesUp} / ↓${bytesDown}`,
    listenError: formatPinportText(port.listen_error ?? undefined),
    hasListenError: typeof port.listen_error === "string" && port.listen_error.length > 0,
    country: formatPinportText(port.country),
    quality: mapQuality(port.quality),
  };
}

export function mapPinportList(page: PageResponse<Pinport>) {
  return { ...page, items: page.items.map(mapPinport) };
}

export function mapPinportRecommendation(recommendation: PinportRecommendation) {
  return {
    ip: recommendation.ip,
    country: formatPinportText(recommendation.country),
    healthyNodes: recommendation.healthy_nodes,
    occupied: recommendation.occupied,
    sameCountry: recommendation.same_country,
    sameUsage: recommendation.same_usage,
    quality: mapQuality(recommendation.quality),
  };
}

export function mapPinportRecommendations(response: ItemsResponse<PinportRecommendation>) {
  return { items: response.items.map(mapPinportRecommendation) };
}
