import { ApiError } from "../../lib/api-client";
import { mapPinportExportError } from "./exportErrors";
import { PINPORT_EXPORT_FORMATS } from "./formats";
import type { PinportExportFormat } from "./formats";

export type ExportScope = "all" | "selected";
export type ExportRequest = { format: PinportExportFormat; ids?: readonly string[] };

export function exportFilename(format: PinportExportFormat): string {
  const extension = PINPORT_EXPORT_FORMATS.find((entry) => entry.name === format)?.extension;
  return `resin-pinned-ports-${format}${extension ?? ""}`;
}

export function buildExportRequest(
  format: PinportExportFormat,
  scope: ExportScope,
  selectedIds: ReadonlySet<string>,
): ExportRequest | undefined {
  if (scope === "all") return { format };
  if (selectedIds.size === 0) return undefined;
  return { format, ids: [...selectedIds] };
}

export function matchesExportRequest(
  previous: ExportRequest | undefined,
  current: ExportRequest | undefined,
): boolean {
  if (!previous || !current || previous.format !== current.format) return false;
  if (!previous.ids || !current.ids) return previous.ids === current.ids;

  const ids = new Set(current.ids);
  return previous.ids.length === ids.size && previous.ids.every((id) => ids.has(id));
}

export function hasExportPublicHost(publicHost: string | null | undefined): boolean {
  return Boolean(publicHost?.trim());
}

export function exportErrorNotice(error: unknown) {
  const failure = mapPinportExportError(error);
  switch (failure.kind) {
    case "needs_public_host":
      return { kind: failure.kind, key: "导出前请先配置公网主机" } as const;
    case "field": {
      const { id, port, field, reason } = failure;
      return {
        kind: failure.kind,
        key: "端口 {{port}}（{{id}}）的 {{field}} 字段无法用此格式表示：{{reason}}",
        params: { id, port, field, reason },
      } as const;
    }
    case "not_found":
      return { kind: failure.kind, key: "所选固定端口不存在" } as const;
    case "other": {
      const code = error instanceof ApiError ? error.code : error instanceof Error ? error.name : "UNKNOWN_ERROR";
      return { kind: failure.kind, key: "{{code}}: {{message}}", params: { code, message: failure.message } } as const;
    }
  }
}
