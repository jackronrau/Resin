import { ApiError } from "../../lib/api-client";

export type PinportExportError =
  | { kind: "needs_public_host" }
  | { kind: "field"; id: string; port: number; field: string; reason: string }
  | { kind: "not_found" }
  | { kind: "other"; message: string };

const fieldErrorPattern = /^pinned port "([^"]+)" \(([0-9]+)\) has an unrepresentable ([a-z_]+) field \((.+)\)$/;

export function mapPinportExportError(error: unknown): PinportExportError {
  if (error instanceof ApiError) {
    if (error.status === 400 && error.message.startsWith("public_host:")) {
      return { kind: "needs_public_host" };
    }
    if (error.status === 404) return { kind: "not_found" };
    if (error.status === 422) {
      const match = fieldErrorPattern.exec(error.message);
      if (match) {
        const [, id, port, field, reason] = match;
        return { kind: "field", id, port: Number(port), field, reason };
      }
    }
  }

  return { kind: "other", message: error instanceof Error ? error.message : String(error) };
}
