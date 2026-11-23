import { describe, expect, it } from "vitest";
import { formatNsTimestamp } from "../extQuality/format";
import { EXT_PINPORT_ZH_TO_EN } from "./i18n";
import { mapPinport, mapPinportList, mapPinportRecommendations } from "./mapping";
import list from "./testdata/list.json";
import port from "./testdata/port.json";
import recommendations from "./testdata/recommendations.json";
import type { ItemsResponse, PageResponse, Pinport, PinportRecommendation, PinportStatus } from "./types";

const sample = port as Pinport;
const sampleList = list as PageResponse<Pinport>;
const sampleRecommendations = recommendations as ItemsResponse<PinportRecommendation>;

describe("pinned port display mapping", () => {
  it.each([
    ["active", "success", "Active"],
    ["degraded", "warning", "Degraded"],
    ["down", "danger", "Down"],
    ["disabled", "muted", "Disabled"],
  ] satisfies [PinportStatus, string, string][])("maps %s to a %s badge with a translation", (status, variant, label) => {
    const display = mapPinport({ ...sample, status });
    expect(display.statusVariant).toBe(variant);
    expect(display.isDown).toBe(status === "down");
    expect(EXT_PINPORT_ZH_TO_EN[display.statusKey]).toBe(label);
  });

  it("formats byte counts and nanosecond timestamps, keeping pagination", () => {
    const display = mapPinportList(sampleList);
    expect(display).toMatchObject({ total: 2, limit: 20, offset: 0 });
    expect(display.items[0]).toMatchObject({
      label: "Main Profile",
      country: "us",
      preferredNodeHash: "aabbcc",
      healthyNodes: 2,
      activeConnections: 1,
      bytesUp: "1.5 KB",
      bytesDown: "1 MB",
      traffic: "↑1.5 KB / ↓1 MB",
      createdAt: formatNsTimestamp(list.items[0].created_at_ns),
      updatedAt: formatNsTimestamp(list.items[0].updated_at_ns),
      lastSwitchedAt: "—",
    });
  });

  it.each([
    { listenError: undefined, expected: false },
    { listenError: null, expected: false },
    { listenError: "", expected: false },
    { listenError: "address already in use", expected: true },
  ])("maps hasListenError to $expected for $listenError", ({ listenError, expected }) => {
    expect(mapPinport({ ...sample, listen_error: listenError }).hasListenError).toBe(expected);
  });

  it("displays a dash for empty strings and missing or zero timestamps", () => {
    const display = mapPinport({
      ...sample, label: "", country: "", listen_error: "", preferred_node_hash: "",
      created_at_ns: 0, updated_at_ns: 0, last_switched_at_ns: null,
    });
    expect(display).toMatchObject({
      label: "—", country: "—", listenError: "—", preferredNodeHash: "—",
      createdAt: "—", updatedAt: "—", lastSwitchedAt: "—", bytesUp: "0 B",
    });
    expect(mapPinport(sample).listenError).toBe("—");
    expect(mapPinport({ ...sample, listen_error: "address already in use" }).listenError).toBe("address already in use");
  });

  it("sorts switch history newest first without changing the response", () => {
    const newer = sample.switch_history[0];
    const older = { from_ip: "192.0.2.3", to_ip: newer.from_ip, at_ns: sample.created_at_ns };
    const switchHistory = [older, newer];
    const display = mapPinport({ ...sample, switch_history: switchHistory });

    expect(display.lastSwitchedAt).toBe(formatNsTimestamp(newer.at_ns));
    expect(display.switchHistory).toEqual([
      { fromIP: newer.from_ip, toIP: newer.to_ip, at: formatNsTimestamp(newer.at_ns) },
      { fromIP: older.from_ip, toIP: older.to_ip, at: formatNsTimestamp(older.at_ns) },
    ]);
    expect(switchHistory).toEqual([older, newer]);
  });

  it("uses the quality mapper for checked, partially checked and null summaries", () => {
    const checked = mapPinport(sampleList.items[0]).quality;
    expect(checked).toEqual({ scoreDisplay: 87, scoreTier: "high", usageKey: "家宽", nativeKey: "近似原生" });

    const unchecked = mapPinport(sample).quality;
    expect(unchecked).toEqual({ scoreDisplay: "未检测", scoreTier: "unrated", usageKey: "未知", nativeKey: "未知" });
    expect(mapPinport({ ...sample, quality: { score: null, usage: null, native: null } }).quality).toEqual(unchecked);
    expect(mapPinport({ ...sample, quality: { score: null, usage: "other", native: null } }).quality).toEqual(unchecked);
    expect(mapPinport({ ...sample, quality: { score: 0, usage: null, native: false } }).quality).toEqual({
      scoreDisplay: 0, scoreTier: "low", usageKey: "未知", nativeKey: "近似非原生",
    });

    const mapped = mapPinportRecommendations(sampleRecommendations);
    expect(mapped.items[0]).toMatchObject({
      ip: "192.0.2.4", healthyNodes: 2, occupied: false, sameCountry: true, sameUsage: true,
      quality: { scoreDisplay: 75, scoreTier: "medium", nativeKey: "近似非原生" },
    });
    expect(mapped.items[1]).toMatchObject({ occupied: true, quality: { nativeKey: "未知" } });
    expect(mapped.items[2].sameCountry).toBe(false);
  });

  it("translates quality keys for every possible usage and native state", () => {
    const usages = [null, "mobile", "hosting", "residential", "business"] as const;
    const nativeStates = [null, false, true] as const;

    for (const usage of usages) {
      for (const native of nativeStates) {
        const { scoreDisplay, usageKey, nativeKey } = mapPinport({ ...sample, quality: { score: null, usage, native } }).quality;
        for (const key of [scoreDisplay, usageKey, nativeKey]) {
          expect(EXT_PINPORT_ZH_TO_EN).toHaveProperty(String(key), expect.stringMatching(/^[A-Za-z]/));
        }
      }
    }
  });
});
