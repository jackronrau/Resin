import { describe, expect, it, vi } from "vitest";
import { ApiError } from "../../lib/api-client";
import { copyS5Link } from "./s5Link";

const id = "pinned-port-id";
const link = "socks5://profile:password@example.test:4000";

describe("copyS5Link", () => {
  it("exports the selected port as a URI and copies its link", async () => {
    const exportFn = vi.fn().mockResolvedValue({ body: link });
    const writeText = vi.fn().mockResolvedValue(undefined);
    await expect(copyS5Link(id, { exportFn, clipboard: { writeText } })).resolves.toEqual({ kind: "copied", link });
    expect(exportFn).toHaveBeenCalledExactlyOnceWith("uri", [id]);
    expect(writeText).toHaveBeenCalledExactlyOnceWith(link);
  });

  it("returns the link for manual copying when the clipboard is missing", async () => {
    await expect(copyS5Link(id, { exportFn: async () => ({ body: link }) }))
      .resolves.toEqual({ kind: "fallback", link });
  });

  it("returns the link for manual copying when the clipboard rejects", async () => {
    const writeText = vi.fn().mockRejectedValue(new Error("permission denied"));
    await expect(copyS5Link(id, { exportFn: async () => ({ body: link }), clipboard: { writeText } }))
      .resolves.toEqual({ kind: "fallback", link });
    expect(writeText).toHaveBeenCalledExactlyOnceWith(link);
  });

  it("recognizes a 400 public_host error", async () => {
    const exportFn = vi.fn().mockRejectedValue(new ApiError(400, "INVALID_ARGUMENT", "public_host: required", null));
    await expect(copyS5Link(id, { exportFn })).resolves.toEqual({ kind: "needs_public_host" });
  });

  it.each([
    new ApiError(404, "NOT_FOUND", "pinned port not found", null),
    new ApiError(500, "INTERNAL_ERROR", "public_host: check failed", null),
    new Error("network unavailable"),
  ])("preserves the message from other export errors (%s)", async (error) => {
    const exportFn = vi.fn().mockRejectedValue(error);
    await expect(copyS5Link(id, { exportFn })).resolves.toEqual({ kind: "error", message: error.message });
  });

  it("copies the first SOCKS5 URI in a multiline export", async () => {
    const body = `\r\nhttp://example.test:80\r\n   ${link}  \r\nsocks5://example.test:4001\r\n`;
    const writeText = vi.fn().mockResolvedValue(undefined);
    await expect(copyS5Link(id, { exportFn: async () => ({ body }), clipboard: { writeText } }))
      .resolves.toEqual({ kind: "copied", link });
    expect(writeText).toHaveBeenCalledExactlyOnceWith(link);
  });

  it("reports an error when the export has no SOCKS5 URI", async () => {
    const writeText = vi.fn();
    await expect(copyS5Link(id, { exportFn: async () => ({ body: "\nhttp://example.test" }), clipboard: { writeText } }))
      .resolves.toEqual({ kind: "error", message: "导出结果中没有 SOCKS5 链接" });
    expect(writeText).not.toHaveBeenCalled();
  });
});
