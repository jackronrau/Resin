import { describe, expect, it } from "vitest";
import { ApiError } from "../../lib/api-client";
import { mapPinportExportError } from "./exportErrors";

describe("pinned port export errors", () => {
  it("recognizes the public host error by both status and prefix", () => {
    const message = "public_host: must be configured before exporting ports";
    expect(mapPinportExportError(new ApiError(400, "INVALID_ARGUMENT", message, null))).toEqual({ kind: "needs_public_host" });
    expect(mapPinportExportError(new ApiError(500, "INTERNAL_ERROR", message, null))).toEqual({ kind: "other", message });
  });

  it("parses the binding ID, port, field and full reason from the Go FieldError message", () => {
    const id = "00000000-0000-4000-8000-000000000001";
    const reason = "contains reserved character ':'";
    const message = 'pinned port "' + id + '" (4000) has an unrepresentable label field (' + reason + ')';
    expect(mapPinportExportError(new ApiError(422, "UNPROCESSABLE", message, null))).toEqual({
      kind: "field", id, port: 4000, field: "label", reason,
    });
  });

  it("recognizes missing selected bindings", () => {
    expect(mapPinportExportError(new ApiError(404, "NOT_FOUND", 'pinned port not found: "missing"', null))).toEqual({
      kind: "not_found",
    });
  });

  it.each([
    new ApiError(400, "INVALID_ARGUMENT", "format: must be one of uri, csv", null),
    new ApiError(422, "UNPROCESSABLE", "unrecognized field error", null),
    new Error("Failed to fetch"),
  ])("preserves other messages ($message)", (error) => {
    expect(mapPinportExportError(error)).toEqual({ kind: "other", message: error.message });
  });
});
