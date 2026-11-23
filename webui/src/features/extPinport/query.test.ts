import { describe, expect, it } from "vitest";
import { buildPinportListParams, buildPinportRecommendationsParams } from "./query";

describe("pinned port queries", () => {
  it("encodes list filters and keeps a zero offset", () => {
    const query = buildPinportListParams({ status: "down", country: "US", label: "A & B", limit: 20, offset: 0 });
    expect(query).toBeInstanceOf(URLSearchParams);
    expect(query.toString()).toBe("status=down&country=US&label=A+%26+B&limit=20&offset=0");
  });

  it("omits empty list filters and unset pagination", () => {
    expect(buildPinportListParams().toString()).toBe("");
    expect(buildPinportListParams({ status: "", country: "", label: "", offset: 5 }).toString()).toBe("offset=5");
  });

  it("only includes force_shared when enabled and accepts an optional limit", () => {
    expect(buildPinportRecommendationsParams().toString()).toBe("");
    expect(buildPinportRecommendationsParams({ force_shared: false, limit: 20 }).toString()).toBe("limit=20");
    expect(buildPinportRecommendationsParams({ force_shared: true }).toString()).toBe("force_shared=true");
    expect(buildPinportRecommendationsParams({ force_shared: true, limit: 5 }).toString()).toBe("force_shared=true&limit=5");
  });
});
