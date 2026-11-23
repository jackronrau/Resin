import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useRef, useState } from "react";
import { Link } from "react-router-dom";
import { Button } from "../../components/ui/Button";
import { Select } from "../../components/ui/Select";
import { apiRequest } from "../../lib/api-client";
import { formatApiErrorMessage } from "../../lib/error-message";
import { exportPinnedPorts } from "./exportClient";
import {
  buildExportRequest,
  exportErrorNotice,
  exportFilename,
  hasExportPublicHost,
  matchesExportRequest,
} from "./exportPanelLogic";
import type { ExportRequest, ExportScope } from "./exportPanelLogic";
import { PINPORT_EXPORT_FORMATS, PINPORT_EXPORT_NOTICE } from "./formats";
import type { PinportExportFormat } from "./formats";
import { usePinportI18n } from "./i18n/usePinportI18n";

const CONFIG_KEY = ["ext-pinned-ports", "export-public-host"] as const;

type ExportPanelProps = {
  ports: readonly { id: string; port: number }[];
  selectedIds: ReadonlySet<string>;
  onToggleSelection: (id: string) => void;
  onClearSelection: () => void;
  onPortsNotFound: () => Promise<void>;
  onClose: () => void;
  showToast: (tone: "success" | "error", message: string) => void;
};

export function ExportPanel({
  ports, selectedIds, onToggleSelection, onClearSelection, onPortsNotFound, onClose, showToast,
}: ExportPanelProps) {
  const t = usePinportI18n();
  const queryClient = useQueryClient();
  const [format, setFormat] = useState<PinportExportFormat>(PINPORT_EXPORT_FORMATS[0].name);
  const [scope, setScope] = useState<ExportScope>(selectedIds.size ? "selected" : "all");
  const previewRef = useRef<HTMLPreElement>(null);
  const publicHost = useQuery({
    queryKey: CONFIG_KEY,
    queryFn: async ({ signal }) => {
      const config = await apiRequest<{ public_host?: string | null }>("/api/v1/ext/config", { signal });
      return config?.public_host ?? "";
    },
    refetchOnMount: "always",
    refetchOnWindowFocus: false,
  });
  const preview = useMutation({
    mutationFn: ({ format, ids }: ExportRequest) => exportPinnedPorts(format, ids),
    gcTime: 0,
    onError: (error) => {
      const { kind } = exportErrorNotice(error);
      if (kind === "needs_public_host") queryClient.setQueryData(CONFIG_KEY, "");
      if (kind === "not_found") void onPortsNotFound();
    },
  });

  const activeScope = selectedIds.size ? scope : "all";
  const request = buildExportRequest(format, activeScope, selectedIds);
  const currentPreview = matchesExportRequest(preview.variables, request);
  const hostReady = publicHost.isSuccess && !publicHost.isFetching;
  const hasHost = hasExportPublicHost(publicHost.data);
  const canExport = hostReady && hasHost && Boolean(request);
  const result = canExport && currentPreview ? preview.data : undefined;
  const error = currentPreview && preview.isError ? exportErrorNotice(preview.error) : undefined;
  const notice = t(PINPORT_EXPORT_NOTICE);
  const description = PINPORT_EXPORT_FORMATS.find((entry) => entry.name === format)?.description;

  function changeScope(next: ExportScope) {
    setScope(next);
    preview.reset();
  }

  async function copyPreview() {
    if (!result) return;
    const element = previewRef.current;
    try {
      await navigator.clipboard.writeText(result.body);
      showToast("success", t("已复制"));
    } catch {
      showToast("error", t("复制失败，请手动复制预览文本"));
      if (element?.isConnected) {
        element.focus();
        const range = document.createRange();
        range.selectNodeContents(element);
        const selection = window.getSelection();
        selection?.removeAllRanges();
        selection?.addRange(range);
      }
    }
  }

  function downloadPreview() {
    if (!result) return;
    const url = URL.createObjectURL(new Blob([result.body], { type: result.contentType }));
    const link = document.createElement("a");
    link.href = url;
    link.download = exportFilename(format);
    document.body.append(link);
    link.click();
    link.remove();
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
  }

  return (
    <section id="pinned-port-export" className="pinned-port-export" aria-labelledby="pinned-port-export-title">
      <div className="list-card-header">
        <h4 id="pinned-port-export-title">{t("导出固定端口")}</h4>
        <Button size="sm" variant="ghost" onClick={onClose}>{t("关闭")}</Button>
      </div>

      <p className="callout callout-warning">{notice}</p>
      <label className="field-group pinned-port-export-format">
        <span>{t("选择导出格式")}</span>
        <Select
          value={format}
          aria-describedby="pinned-port-export-format-description"
          onChange={(event) => {
            setFormat(event.currentTarget.value as PinportExportFormat);
            preview.reset();
          }}
        >
          {PINPORT_EXPORT_FORMATS.map(({ name }) => <option key={name} value={name}>{name}</option>)}
        </Select>
        <span className="muted" id="pinned-port-export-format-description">
          {description && t(description).split(notice, 1)[0].trim()}
        </span>
      </label>

      <fieldset className="pinned-port-export-options">
        <legend>{t("导出范围")}</legend>
        <label className="pinned-ports-checkbox">
          <input type="radio" name="pinned-port-export-scope" checked={activeScope === "all"} onChange={() => changeScope("all")} />
          {t("全部端口")}
        </label>
        <label className="pinned-ports-checkbox">
          <input
            type="radio"
            name="pinned-port-export-scope"
            checked={activeScope === "selected"}
            disabled={selectedIds.size === 0}
            onChange={() => changeScope("selected")}
          />
          {t("已勾选的 {{count}} 个端口", { count: selectedIds.size })}
        </label>
      </fieldset>

      {ports.length > 0 && (
        <fieldset className="pinned-port-export-options">
          <legend>{t("勾选当前页端口")}</legend>
          <div className="pinned-port-export-ports">
            {ports.map(({ id, port }) => (
              <label className="pinned-ports-checkbox" key={id}>
                <input
                  type="checkbox"
                  checked={selectedIds.has(id)}
                  onChange={(event) => {
                    onToggleSelection(id);
                    if (event.currentTarget.checked) changeScope("selected");
                    else if (selectedIds.size === 1) changeScope("all");
                    else if (activeScope === "selected") preview.reset();
                  }}
                />
                {port}
              </label>
            ))}
          </div>
        </fieldset>
      )}

      {publicHost.isFetching && <p className="muted" role="status">{t("正在读取公网主机配置…")}</p>}
      {publicHost.isError && (
        <div className="callout callout-error">
          <p role="alert">{formatApiErrorMessage(publicHost.error, t)}</p>
          <Button size="sm" variant="secondary" onClick={() => void publicHost.refetch()}>{t("重试")}</Button>
        </div>
      )}
      {((hostReady && !hasHost) || error?.kind === "needs_public_host") && (
        <p className="callout" role="status">
          {t("导出前请先配置公网主机")}{" "}
          <Link className="pinned-port-export-settings" to="/ext-settings">{t("前往扩展设置")}</Link>
        </p>
      )}
      {error && error.kind !== "needs_public_host" && (
        <div className="callout callout-error">
          <p role="alert">{t(error.key, "params" in error ? error.params : undefined)}</p>
          {error.kind === "not_found" && request?.ids && (
            <Button size="sm" variant="secondary" onClick={() => {
              onClearSelection();
              changeScope("all");
            }}>
              {t("清除已勾选端口")}
            </Button>
          )}
        </div>
      )}

      <div className="pinned-ports-actions">
        <Button
          size="sm"
          disabled={!canExport || preview.isPending}
          onClick={() => { if (request) preview.mutate(request); }}
        >
          {t(preview.isPending ? "正在生成预览…" : "预览")}
        </Button>
        <Button size="sm" variant="secondary" disabled={!result} onClick={() => void copyPreview()}>{t("复制")}</Button>
        <Button size="sm" variant="secondary" disabled={!result} onClick={downloadPreview}>{t("下载")}</Button>
      </div>
      {result && (
        <pre className="pinned-port-export-preview" ref={previewRef} tabIndex={0} aria-label={t("导出预览")}>
          {result.body}
        </pre>
      )}
    </section>
  );
}
