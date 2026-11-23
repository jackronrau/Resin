import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import type { FormEvent } from "react";
import { useLocation, useNavigate } from "react-router-dom";
import { Button } from "../../components/ui/Button";
import { Card } from "../../components/ui/Card";
import { Input } from "../../components/ui/Input";
import { OffsetPagination } from "../../components/ui/OffsetPagination";
import { Select } from "../../components/ui/Select";
import { ToastContainer } from "../../components/ui/Toast";
import { useToast } from "../../hooks/useToast";
import { ApiError } from "../../lib/api-client";
import { formatApiErrorMessage } from "../../lib/error-message";
import { usageKey } from "../extQuality/mapping";
import { QUALITY_USAGES } from "../extQuality/types";
import { pinportApi } from "./api";
import { ExportPanel } from "./ExportPanel";
import { usePinportI18n } from "./i18n/usePinportI18n";
import { mapPinportList, PINPORT_STATUS_BADGES } from "./mapping";
import { PinnedPortConfirmDialog } from "./PinnedPortConfirmDialog";
import { PinnedPortDrawer } from "./PinnedPortDrawer";
import { PinnedPortsTable } from "./PinnedPortsTable";
import {
  applyFilters,
  initPinnedPortsPageState,
  parseDeepLinkPort,
  resetFilters,
  resolveDeepLinkPort,
  setPage,
  setPageSize,
  toListQuery,
} from "./pinnedPortsPageState";
import type { PinnedPortsFilters } from "./pinnedPortsPageState";
import { INVALID_LABEL_KEY } from "./portDrawerLogic";
import { S5Toasts } from "./S5Toasts";
import type { PinportBatchBody, PinportCreateBody } from "./types";
import { useS5Toasts } from "./useS5Toasts";
import { validateBatchLabelPrefix, validateCount, validateIPv4, validateLabel, validateMinScore, validatePort } from "./validation";
import "./pinnedPorts.css";

const LIST_KEY = ["ext-pinned-ports", "list"] as const;
// The list API accepts this limit, which covers every possible TCP port.
const DEEP_LINK_LIST_PARAMS = { limit: 100_000 } as const;
const PAGE_SIZES = [20, 50, 100] as const;

type CreateMode = "single" | "batch";
type RowAction = { kind: "set-enabled"; id: string; enabled: boolean } | { kind: "delete"; id: string };
type CreateRequest =
  | { mode: "single"; body: PinportCreateBody }
  | { mode: "batch"; body: PinportBatchBody };

function PinnedPortCreateDialog({
  mode,
  onClose,
  onCreated,
}: {
  mode: CreateMode;
  onClose: () => void;
  onCreated: (message: string) => void;
}) {
  const t = usePinportI18n();
  const dialogRef = useRef<HTMLDialogElement>(null);
  const [validationError, setValidationError] = useState("");
  const mutation = useMutation({
    mutationFn: async (request: CreateRequest) => {
      if (request.mode === "batch") {
        const response = await pinportApi.batch(request.body);
        return t("已创建 {{count}} 个固定端口", { count: response.items.length });
      }
      await pinportApi.create(request.body);
      return t("固定端口已创建");
    },
    onSuccess: onCreated,
  });

  useEffect(() => {
    const dialog = dialogRef.current;
    dialog?.showModal();
    return () => dialog?.close();
  }, []);

  function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (mutation.isPending) return;

    mutation.reset();
    const form = event.currentTarget;
    const fields = new FormData(form);
    const value = (key: string) => String(fields.get(key) ?? "");
    const optionalNumber = (key: string) => {
      const input = form.elements.namedItem(key);
      if (input instanceof HTMLInputElement && input.validity.badInput) return NaN;
      const raw = value(key);
      return raw === "" ? undefined : Number(raw);
    };
    setValidationError("");

    if (mode === "single") {
      const ip = value("ip").trim();
      const port = optionalNumber("port");
      const label = value("label");

      if (!validateIPv4(ip)) return setValidationError("请输入有效的 IPv4 地址");
      if (!validatePort(port)) return setValidationError("端口必须是 1–65535 之间的整数");
      if (!validateLabel(label)) return setValidationError(INVALID_LABEL_KEY);

      mutation.mutate({ mode, body: { ip, port, label: label || undefined, force_shared: fields.has("force_shared") } });
      return;
    }

    const count = optionalNumber("count") ?? NaN;
    const minScore = optionalNumber("min_score");
    const labelPrefix = value("label_prefix");
    const native = value("native");

    if (!validateCount(count)) return setValidationError("数量必须是 1–100 之间的整数");
    if (!validateMinScore(minScore)) return setValidationError("最低质量分必须是 0–100 之间的整数");
    if (!validateBatchLabelPrefix(labelPrefix, count)) {
      return setValidationError("带编号的备注最多 128 个字符，且前缀不能包含控制字符");
    }

    mutation.mutate({
      mode,
      body: {
        country: value("country").trim().toLowerCase(),
        usage: value("usage"),
        min_score: minScore,
        native: native === "" ? undefined : native === "true",
        count,
        label_prefix: labelPrefix,
      },
    });
  }

  const error = mutation.error;
  let errorMessage = validationError ? t(validationError) : "";
  if (error) {
    errorMessage = mode === "batch" && error instanceof ApiError && error.status === 409
      ? error.message
      : formatApiErrorMessage(error, t);
  }

  return (
    <dialog
      ref={dialogRef}
      className="card modal-card pinned-ports-dialog"
      aria-labelledby="pinned-ports-create-title"
      onCancel={(event) => {
        event.preventDefault();
        if (!mutation.isPending) onClose();
      }}
    >
      <div className="modal-header">
        <h3 id="pinned-ports-create-title">{t(mode === "single" ? "创建固定端口" : "批量创建")}</h3>
      </div>

      <form onSubmit={handleSubmit} noValidate>
        <fieldset className="form-grid" disabled={mutation.isPending}>
          {mode === "single" ? (
            <>
              <label className="field-group">
                <span className="field-label">{t("出口 IP")}</span>
                <Input name="ip" placeholder="192.0.2.1" required />
              </label>
              <label className="field-group">
                <span className="field-label">{t("端口")}</span>
                <Input name="port" type="number" min={1} max={65535} placeholder={t("留空自动分配端口")} />
              </label>
              <label className="field-group field-span-2">
                <span className="field-label">{t("备注")}</span>
                <Input name="label" />
              </label>
              <label className="pinned-ports-checkbox field-span-2">
                <input name="force_shared" type="checkbox" />
                {t("允许共享出口 IP")}
              </label>
            </>
          ) : (
            <>
              <label className="field-group">
                <span className="field-label">{t("国家/地区")}</span>
                <Input name="country" placeholder="US" />
              </label>
              <label className="field-group">
                <span className="field-label">{t("IP 类型")}</span>
                <Select name="usage">
                  <option value="">{t("无限制")}</option>
                  {QUALITY_USAGES.map((usage) => <option key={usage} value={usage}>{t(usageKey(usage))}</option>)}
                </Select>
              </label>
              <label className="field-group">
                <span className="field-label">{t("最低质量分")}</span>
                <Input name="min_score" type="number" min={0} max={100} />
              </label>
              <label className="field-group">
                <span className="field-label">{t("原生 IP（近似）")}</span>
                <Select name="native">
                  <option value="">{t("无限制")}</option>
                  <option value="true">{t("近似原生")}</option>
                  <option value="false">{t("近似非原生")}</option>
                </Select>
              </label>
              <label className="field-group">
                <span className="field-label">{t("创建数量")}</span>
                <Input name="count" type="number" min={1} max={100} defaultValue={1} required />
              </label>
              <label className="field-group">
                <span className="field-label">{t("备注前缀")}</span>
                <Input name="label_prefix" />
              </label>
            </>
          )}
        </fieldset>

        {errorMessage && <p className="callout callout-error" role="alert">{errorMessage}</p>}
        <div className="pinned-ports-actions">
          <Button variant="secondary" onClick={onClose} disabled={mutation.isPending}>{t("取消")}</Button>
          <Button type="submit" disabled={mutation.isPending}>
            {t(mutation.isPending ? "正在创建…" : mode === "single" ? "新建" : "批量创建")}
          </Button>
        </div>
      </form>
    </dialog>
  );
}

export function PinnedPortsPage() {
  const t = usePinportI18n();
  const queryClient = useQueryClient();
  const location = useLocation();
  const navigate = useNavigate();
  const { toasts, showToast, dismissToast } = useToast();
  const { toasts: s5Toasts, showToast: showS5Toast, dismissToast: dismissS5Toast } = useS5Toasts();
  const [listState, setListState] = useState(() => initPinnedPortsPageState(PAGE_SIZES[0]));
  const [createMode, setCreateMode] = useState<CreateMode>();
  const [selectedIds, setSelectedIds] = useState(() => new Set<string>());
  const [exportOpen, setExportOpen] = useState(false);
  const [detailTarget, setDetailTarget] = useState<{ id: string; section?: "recommendations" }>();
  const [deleteTarget, setDeleteTarget] = useState<{ id: string; port: number }>();

  const listParams = toListQuery(listState);
  const listQuery = useQuery({
    queryKey: [...LIST_KEY, listParams],
    queryFn: () => pinportApi.list(listParams),
    select: mapPinportList,
  });

  useEffect(() => {
    const params = new URLSearchParams(location.search);
    const value = params.get("port");
    if (value === null) return;

    params.delete("port");
    function clearDeepLink() {
      void navigate({ pathname: location.pathname, search: params.toString(), hash: location.hash }, {
        replace: true,
        state: location.state,
      });
    }

    if (parseDeepLinkPort(value) === undefined) {
      clearDeepLink();
      return;
    }

    let current = true;
    void queryClient.fetchQuery({
      queryKey: [...LIST_KEY, DEEP_LINK_LIST_PARAMS],
      queryFn: () => pinportApi.list(DEEP_LINK_LIST_PARAMS),
    }).then(({ items }) => {
      if (!current) return;
      const target = resolveDeepLinkPort(location.search, items);
      if (target?.id !== undefined) setDetailTarget({ id: target.id });
      else if (target?.notFound !== undefined) showToast("error", t("未找到固定端口 {{port}}", { port: target.notFound }));
      clearDeepLink();
    }, (error: unknown) => {
      if (!current) return;
      showToast("error", formatApiErrorMessage(error, t));
      clearDeepLink();
    });

    return () => { current = false; };
  }, [location, navigate, queryClient, showToast, t]);

  async function refreshList(message: string) {
    showToast("success", message);
    await queryClient.invalidateQueries({ queryKey: LIST_KEY });
  }

  const rowAction = useMutation({
    mutationFn: async (action: RowAction) => {
      if (action.kind === "delete") await pinportApi.remove(action.id);
      else await pinportApi.patch(action.id, { enabled: action.enabled });
    },
    onSuccess: async (_, action) => {
      if (action.kind === "delete") {
        setDeleteTarget(undefined);
        setDetailTarget((current) => current?.id === action.id ? undefined : current);
        setSelectedIds((current) => {
          const next = new Set(current);
          next.delete(action.id);
          return next;
        });
      }
      await refreshList(t(action.kind === "delete" ? "固定端口已删除" : "固定端口已更新"));
    },
    onError: (error, action) => {
      if (action.kind === "set-enabled") showToast("error", formatApiErrorMessage(error, t));
    },
  });
  const total = listQuery.data?.total ?? 0;
  const totalPages = Math.max(1, Math.ceil(total / listState.pageSize));
  if (listQuery.data && listState.page >= totalPages) {
    setListState(setPage(listState, totalPages - 1));
  }

  function changeFilter<Key extends keyof PinnedPortsFilters>(key: Key, value: PinnedPortsFilters[Key]) {
    setListState((state) => ({ ...state, draft: { ...state.draft, [key]: value } }));
  }

  function toggleSelection(id: string) {
    setSelectedIds((current) => {
      const next = new Set(current);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  }

  function confirmDelete(id: string, port: number) {
    rowAction.reset();
    setDeleteTarget({ id, port });
  }

  return (
    <section className="nodes-page pinned-ports-page" data-selected-id={detailTarget?.id} data-section={detailTarget?.section}>
      <header className="module-header">
        <div>
          <h2>{t("固定端口")}</h2>
          <p className="module-description">{t("管理绑定到固定出口 IP 的 SOCKS5 端口。")}</p>
        </div>
        <div className="pinned-ports-actions">
          <Button variant="secondary" onClick={() => setCreateMode("batch")}>{t("批量创建")}</Button>
          <Button onClick={() => setCreateMode("single")}>{t("新建")}</Button>
        </div>
      </header>

      <Card className="filter-card platform-list-card platform-directory-card">
        <form
          className="pinned-ports-filters"
          aria-label={t("筛选固定端口")}
          onSubmit={(event) => {
            event.preventDefault();
            setListState(applyFilters);
          }}
        >
          <label className="field-group">
            <span>{t("状态")}</span>
            <Select
              value={listState.draft.status}
              onChange={(event) => changeFilter("status", event.currentTarget.value as PinnedPortsFilters["status"])}
            >
              <option value="">{t("全部")}</option>
              {Object.entries(PINPORT_STATUS_BADGES).map(([value, { statusKey }]) => (
                <option key={value} value={value}>{t(statusKey)}</option>
              ))}
            </Select>
          </label>
          <label className="field-group">
            <span>{t("国家/地区")}</span>
            <Input value={listState.draft.country} onChange={(event) => changeFilter("country", event.currentTarget.value)} />
          </label>
          <label className="field-group">
            <span>{t("备注")}</span>
            <Input value={listState.draft.label} onChange={(event) => changeFilter("label", event.currentTarget.value)} />
          </label>
          <div className="pinned-ports-actions">
            <Button size="sm" type="submit">{t("应用")}</Button>
            <Button size="sm" variant="secondary" onClick={() => setListState(resetFilters)}>{t("重置")}</Button>
          </div>
        </form>
      </Card>

      <Card className="pinned-ports-list platform-cards-container subscriptions-table-card">
        <div className="list-card-header">
          <div>
            <h3 id="pinned-ports-list-title">{t("固定端口列表")}</h3>
            <p>{t("共 {{total}} 个固定端口", { total })}</p>
          </div>
          <Button
            size="sm"
            variant="secondary"
            aria-expanded={exportOpen}
            aria-controls={exportOpen ? "pinned-port-export" : undefined}
            onClick={() => setExportOpen((open) => !open)}
          >
            {t("导出")}
          </Button>
        </div>
        {exportOpen && (
          <ExportPanel
            ports={listQuery.data?.items ?? []}
            selectedIds={selectedIds}
            onToggleSelection={toggleSelection}
            onClearSelection={() => setSelectedIds(new Set())}
            onPortsNotFound={() => queryClient.invalidateQueries({ queryKey: LIST_KEY })}
            onClose={() => setExportOpen(false)}
            showToast={showToast}
          />
        )}
        {listQuery.isPending && <p className="muted" role="status">{t("正在加载固定端口…")}</p>}
        {listQuery.isError && <p className="callout callout-error" role="alert">{formatApiErrorMessage(listQuery.error, t)}</p>}
        {listQuery.data && (listQuery.data.items.length ? (
          <PinnedPortsTable
            ports={listQuery.data.items}
            selectedIds={selectedIds}
            actionsDisabled={rowAction.isPending}
            onToggleSelection={toggleSelection}
            onOpen={(id, section) => setDetailTarget({ id, section })}
            onToggleEnabled={(id, enabled) => rowAction.mutate({ kind: "set-enabled", id, enabled })}
            onDelete={confirmDelete}
            showS5Toast={showS5Toast}
          />
        ) : <p className="empty-box">{t("无固定端口")}</p>)}

        <OffsetPagination
          page={listState.page}
          totalPages={totalPages}
          totalItems={total}
          pageSize={listState.pageSize}
          pageSizeOptions={PAGE_SIZES}
          disabled={listQuery.isPending}
          onPageChange={(page) => setListState((state) => setPage(state, page))}
          onPageSizeChange={(pageSize) => setListState((state) => setPageSize(state, pageSize))}
        />
      </Card>

      <ToastContainer toasts={toasts} onDismiss={dismissToast} />
      <S5Toasts toasts={s5Toasts} onDismiss={dismissS5Toast} />
      {createMode && (
        <PinnedPortCreateDialog
          mode={createMode}
          onClose={() => setCreateMode(undefined)}
          onCreated={(message) => {
            setCreateMode(undefined);
            void refreshList(message);
          }}
        />
      )}
      {detailTarget && (
        <PinnedPortDrawer
          key={detailTarget.id}
          id={detailTarget.id}
          focusRecommendations={detailTarget.section === "recommendations"}
          onClose={() => setDetailTarget(undefined)}
          onChanged={refreshList}
          onDelete={(port) => confirmDelete(detailTarget.id, port)}
          showS5Toast={showS5Toast}
        />
      )}
      {deleteTarget && (
        <PinnedPortConfirmDialog
          title={t("删除固定端口")}
          message={t("确定删除固定端口 {{port}}？", { port: deleteTarget.port })}
          error={rowAction.error ? formatApiErrorMessage(rowAction.error, t) : ""}
          pending={rowAction.isPending}
          confirmLabel={t("删除")}
          destructive
          onCancel={() => setDeleteTarget(undefined)}
          onConfirm={() => rowAction.mutate({ kind: "delete", id: deleteTarget.id })}
        />
      )}
    </section>
  );
}
