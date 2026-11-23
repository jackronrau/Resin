import { describe, expect, it } from "vitest";
import { EXT_PINPORT_ZH_TO_EN } from "./i18n";
import {
  buildPatchBody,
  canSelectRecommendation,
  recommendationMarks,
  recommendationQuery,
  sortSwitchHistory,
  switchConfirmation,
} from "./portDrawerLogic";
import { pinportRequests } from "./requests";
import recommendations from "./testdata/recommendations.json";

describe("pinned port drawer", () => {
  it("builds individual PATCH bodies and keeps false and empty values", () => {
    expect(buildPatchBody({ field: "enabled", value: false })).toEqual({ enabled: false });
    expect(buildPatchBody({ field: "enabled", value: true })).toEqual({ enabled: true });
    expect(buildPatchBody({ field: "force_shared", value: false })).toEqual({ force_shared: false });
    expect(buildPatchBody({ field: "force_shared", value: true })).toEqual({ force_shared: true });
    expect(buildPatchBody({ field: "label", value: "" })).toEqual({ label: "" });
    expect(buildPatchBody({ field: "label", value: " Work " })).toEqual({ label: " Work " });
    expect(buildPatchBody({ field: "label", value: "🚀".repeat(128) })).toEqual({ label: "🚀".repeat(128) });
    expect(buildPatchBody({ field: "label", value: "🚀".repeat(129) })).toBeUndefined();
    expect(buildPatchBody({ field: "label", value: "bad\tlabel" })).toBeUndefined();
  });

  it("allows free IPs and provides a hint for occupied IPs when sharing is disabled", () => {
    const binding = { force_shared: false };
    expect(canSelectRecommendation(binding, { occupied: false })).toEqual({ selectable: true, hintKey: undefined });
    expect(canSelectRecommendation(binding, { occupied: true })).toEqual({
      selectable: false,
      hintKey: "需先为本端口开启 force_shared 才能切换到已占用 IP",
    });
  });

  it("allows both free and occupied IPs without a hint when sharing is enabled", () => {
    const binding = { force_shared: true };
    expect(canSelectRecommendation(binding, { occupied: false })).toEqual({ selectable: true, hintKey: undefined });
    expect(canSelectRecommendation(binding, { occupied: true })).toEqual({ selectable: true, hintKey: undefined });
  });

  it("requests occupied IPs only when the inclusion checkbox is checked", () => {
    const endpoint = "/api/v1/ext/pinned-ports/id/recommendations";
    expect(pinportRequests.recommendations("id", recommendationQuery(false)).path).toBe(endpoint);
    expect(pinportRequests.recommendations("id", recommendationQuery(true)).path).toBe(endpoint + "?force_shared=true");
  });

  it("includes the unchanged port and both IPs in the switch confirmation", () => {
    const { key, params } = switchConfirmation(20000, "192.0.2.1", "192.0.2.2");
    expect(key).toContain("端口号 {{port}} 保持不变");
    expect(EXT_PINPORT_ZH_TO_EN[key]).toContain("The port number will stay {{port}}.");
    expect(params).toEqual({ port: 20000, fromIP: "192.0.2.1", toIP: "192.0.2.2" });
  });

  it("maps each true recommendation flag to a badge", () => {
    const recommendation = recommendations.items[0];
    expect(recommendationMarks(recommendation)).toEqual(["同国家/地区", "同 IP 类型"]);
    expect(recommendationMarks({ ...recommendation, occupied: true })).toEqual(["同国家/地区", "同 IP 类型", "已占用"]);
    expect(recommendationMarks({ ...recommendation, same_country: false, same_usage: false })).toEqual([]);
  });

  it("sorts switch history newest first and preserves the original response", () => {
    const older = { from_ip: "192.0.2.1", to_ip: "192.0.2.2", at_ns: 1_000_000 };
    const newer = { from_ip: older.to_ip, to_ip: "192.0.2.3", at_ns: 2_000_000 };
    const history = [older, newer];

    expect(sortSwitchHistory(history)).toEqual([newer, older]);
    expect(history).toEqual([older, newer]);
    expect(sortSwitchHistory([])).toEqual([]);
    expect(sortSwitchHistory(null)).toEqual([]);
  });
});
