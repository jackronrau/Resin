import { describe, expect, it } from "vitest";
import { ApiError } from "../../lib/api-client";
import {
  buildExportRequest,
  exportErrorNotice,
  exportFilename,
  hasExportPublicHost,
  matchesExportRequest,
} from "./exportPanelLogic";

describe("export filenames", () => {
  it.each([
    ["uri", "resin-pinned-ports-uri.txt"],
    ["hpup", "resin-pinned-ports-hpup.txt"],
    ["upahp", "resin-pinned-ports-upahp.txt"],
    ["csv", "resin-pinned-ports-csv.csv"],
    ["json", "resin-pinned-ports-json.json"],
    ["bitbrowser", "resin-pinned-ports-bitbrowser.txt"],
  ] as const)("names %s downloads", (format, filename) => {
    expect(exportFilename(format)).toBe(filename);
  });
});

describe("export scope", () => {
  const selected = new Set(["port-one", "port-two"]);

  it("omits IDs when exporting all ports, even when rows are checked", () => {
    expect(buildExportRequest("csv", "all", selected)).toEqual({ format: "csv" });
  });

  it("includes all selected IDs for a selected-ports export", () => {
    expect(buildExportRequest("json", "selected", selected)).toEqual({
      format: "json",
      ids: ["port-one", "port-two"],
    });
  });

  it("prevents an empty selection from becoming an all-ports request", () => {
    expect(buildExportRequest("uri", "selected", new Set())).toBeUndefined();
  });

  it("only uses a preview for the current format and same group of ports", () => {
    const previous = buildExportRequest("uri", "selected", selected);
    expect(matchesExportRequest(previous, buildExportRequest("uri", "selected", new Set([...selected].reverse())))).toBe(true);
    expect(matchesExportRequest(previous, buildExportRequest("csv", "selected", selected))).toBe(false);
    expect(matchesExportRequest(previous, buildExportRequest("uri", "all", selected))).toBe(false);
    expect(matchesExportRequest(previous, buildExportRequest("uri", "selected", new Set(["port-one", "port-three"])))).toBe(false);
  });
});

describe("export public host", () => {
  it.each([undefined, null, "", " \t "])("disables export with public_host = %j", (host) => {
    expect(hasExportPublicHost(host)).toBe(false);
  });

  it("allows export with a configured host", () => {
    expect(hasExportPublicHost("proxy.example.com")).toBe(true);
  });
});

describe("export error notices", () => {
  it("links the public host error to the configuration notice", () => {
    const error = new ApiError(400, "INVALID_ARGUMENT", "public_host: must be configured before exporting ports", null);
    expect(exportErrorNotice(error)).toEqual({ kind: "needs_public_host", key: "导出前请先配置公网主机" });
  });

  it("preserves the port, ID, field and reason of a field error", () => {
    const reason = "contains reserved character ':'";
    const error = new ApiError(422, "UNPROCESSABLE", `pinned port "missing-escape" (4000) has an unrepresentable label field (${reason})`, null);
    expect(exportErrorNotice(error)).toEqual({
      kind: "field",
      key: "端口 {{port}}（{{id}}）的 {{field}} 字段无法用此格式表示：{{reason}}",
      params: { id: "missing-escape", port: 4000, field: "label", reason },
    });
  });

  it("uses the missing selection notice for a 404", () => {
    const error = new ApiError(404, "NOT_FOUND", 'pinned port not found: "missing"', null);
    expect(exportErrorNotice(error)).toEqual({ kind: "not_found", key: "所选固定端口不存在" });
  });

  it("preserves the error code and message in the fallback notice", () => {
    const error = new ApiError(500, "INTERNAL_ERROR", "export failed", null);
    expect(exportErrorNotice(error)).toEqual({
      kind: "other",
      key: "{{code}}: {{message}}",
      params: { code: "INTERNAL_ERROR", message: "export failed" },
    });
  });
});
