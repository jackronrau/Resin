import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { X } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import type { FormEvent, KeyboardEvent } from "react";
import { Badge } from "../../components/ui/Badge";
import { Button } from "../../components/ui/Button";
import { Card } from "../../components/ui/Card";
import { Input } from "../../components/ui/Input";
import { formatApiErrorMessage } from "../../lib/error-message";
import { pinportApi } from "./api";
import { CopyS5LinkButton } from "./CopyS5LinkButton";
import { PINPORT_EMPTY } from "./format";
import { usePinportI18n } from "./i18n/usePinportI18n";
import { mapPinport, mapPinportRecommendation } from "./mapping";
import { PinnedPortConfirmDialog } from "./PinnedPortConfirmDialog";
import { PinnedPortQualityBadges } from "./PinnedPortQualityBadges";
import {
  buildPatchBody,
  canSelectRecommendation,
  INVALID_LABEL_KEY,
  recommendationMarks,
  recommendationQuery,
  sortSwitchHistory,
  switchConfirmation,
} from "./portDrawerLogic";
import type { PortEdit } from "./portDrawerLogic";
import type { PinportPatchBody } from "./types";
import type { S5Toast } from "./useS5Toasts";

type Props = {
  id: string;
  focusRecommendations: boolean;
  onClose: () => void;
  onDelete: (port: number) => void;
  onChanged: (message: string) => Promise<void>;
  showS5Toast: (toast: S5Toast) => void;
};

type PortChange =
  | { kind: "patch"; body: PinportPatchBody; fromRecommendations: boolean }
  | { kind: "switch"; toIP: string; fromIP: string };

function focusSection(heading: HTMLHeadingElement | null) {
  heading?.focus({ preventScroll: true });
  heading?.scrollIntoView({ block: "start" });
}

export function PinnedPortDrawer({ id, focusRecommendations, onClose, onDelete, onChanged, showS5Toast }: Props) {
  const t = usePinportI18n();
  const queryClient = useQueryClient();
  const drawer = useRef<HTMLDivElement>(null);
  const recommendationsHeading = useRef<HTMLHeadingElement>(null);
  const [includeOccupied, setIncludeOccupied] = useState(false);
  const [selectedIP, setSelectedIP] = useState("");
  const [confirmSwitch, setConfirmSwitch] = useState<ReturnType<typeof switchConfirmation>>();
  const [invalidLabel, setInvalidLabel] = useState(false);

  const detailKey = ["ext-pinned-ports", "detail", id] as const;
  const recommendationsKey = ["ext-pinned-ports", "recommendations", id] as const;
  const detailQuery = useQuery({ queryKey: detailKey, queryFn: () => pinportApi.get(id), retry: false });
  const detail = detailQuery.data;
  const originIP = detail?.ip;
  const recommendations = useQuery({
    queryKey: [...recommendationsKey, originIP, includeOccupied],
    queryFn: () => pinportApi.recommendations(id, recommendationQuery(includeOccupied)),
    enabled: detail !== undefined,
    retry: false,
  });

  const change = useMutation({
    mutationFn: (action: PortChange) => action.kind === "patch"
      ? pinportApi.patch(id, action.body)
      : pinportApi.switchIP(id, action.toIP),
    onSuccess: async (updated, action) => {
      await queryClient.cancelQueries({ queryKey: detailKey });
      queryClient.setQueryData(detailKey, updated);
      let message = t("固定端口已更新");
      if (action.kind === "switch") {
        setConfirmSwitch(undefined);
        setSelectedIP("");
        const latest = sortSwitchHistory(updated.switch_history)[0];
        message = t("端口 {{port}} 不变，出口 IP 已从 {{fromIP}} 切换为 {{toIP}}", {
          port: updated.port,
          fromIP: latest?.from_ip ?? action.fromIP,
          toIP: updated.ip,
        });
      }
      await Promise.all([
        onChanged(message),
        queryClient.invalidateQueries({ queryKey: detailKey }),
        queryClient.invalidateQueries({ queryKey: recommendationsKey }),
      ]);
    },
  });

  useEffect(() => {
    const trigger = document.activeElement;
    drawer.current?.querySelector<HTMLButtonElement>("[data-close-drawer]")?.focus();
    return () => {
      if (trigger instanceof HTMLElement) trigger.focus();
    };
  }, []);

  const hasDetail = detail !== undefined;
  useEffect(() => {
    if (focusRecommendations && hasDetail) focusSection(recommendationsHeading.current);
  }, [focusRecommendations, hasDetail]);

  function close() {
    if (!change.isPending) onClose();
  }

  function handleKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    if (event.key === "Escape") {
      event.preventDefault();
      close();
    }
    if (event.key !== "Tab") return;

    const controls = event.currentTarget.querySelectorAll<HTMLElement>(
      "button:not(:disabled), input:not(:disabled):not([tabindex='-1'])",
    );
    const first = controls[0];
    const last = controls[controls.length - 1];
    if (event.target === (event.shiftKey ? first : last)) {
      event.preventDefault();
      (event.shiftKey ? last : first).focus();
    }
  }

  function patch(edit: PortEdit, fromRecommendations = false) {
    const body = buildPatchBody(edit);
    if (edit.field === "label") setInvalidLabel(body === undefined);
    if (body) change.mutate({ kind: "patch", body, fromRecommendations });
    else change.reset();
  }

  function saveLabel(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (change.isPending) return;
    patch({ field: "label", value: String(new FormData(event.currentTarget).get("label") ?? "") });
  }

  const view = detail && mapPinport(detail);
  const items = recommendations.data?.items ?? [];
  const selected = items.find((item) => item.ip === selectedIP);
  const canSwitch = detail && selected && canSelectRecommendation(detail, selected).selectable;
  const tabbableIP = canSwitch ? selectedIP : detail && items.find((item) => canSelectRecommendation(detail, item).selectable)?.ip;
  const occupied = items.find((item) => item.occupied);
  const sharingHint = detail && occupied && canSelectRecommendation(detail, occupied).hintKey;
  const mutationError = change.error ? formatApiErrorMessage(change.error, t) : "";

  return (
    <>
      <div
        ref={drawer}
        className="drawer-overlay"
        role="dialog"
        aria-modal="true"
        aria-labelledby="pinned-port-detail-title"
        onClick={(event) => { if (event.target === event.currentTarget) close(); }}
        onKeyDown={handleKeyDown}
      >
        <Card className="drawer-panel pinned-port-drawer">
          <div className="drawer-header">
            <div>
              <h3 id="pinned-port-detail-title">{t("固定端口详情")}</h3>
              {view && <p className="mono">{view.port} · {view.ip}</p>}
            </div>
            <Button data-close-drawer variant="ghost" size="sm" aria-label={t("关闭详情面板")} onClick={close}>
              <X size={16} />
            </Button>
          </div>
          {detailQuery.isPending && <p className="muted" role="status">{t("正在加载固定端口详情…")}</p>}
          {detailQuery.isError && <p className="callout callout-error" role="alert">{formatApiErrorMessage(detailQuery.error, t)}</p>}
          {detail && view && (
            <div className="platform-drawer-layout">
              {view.isDown && (
                <div className="callout callout-error pinned-port-down">
                  <strong role="alert">{t("无可用节点，已拒绝新连接，请从推荐中选择替代 IP")}</strong>
                  <Button size="sm" variant="secondary" onClick={() => focusSection(recommendationsHeading.current)}>
                    {t("查看推荐")}
                  </Button>
                </div>
              )}

              <section className="platform-drawer-section">
                <dl className="pinned-port-fields">
                  {([
                    ["ID", view.id],
                    ["端口", view.port],
                    ["出口 IP", view.ip],
                    ["状态", <Badge variant={view.statusVariant}>{t(view.statusKey)}</Badge>],
                    ["国家/地区", view.country],
                    ["质量", <PinnedPortQualityBadges quality={view.quality} />],
                    ["备注", view.label],
                    ["健康节点数", view.healthyNodes],
                    ["当前连接数", view.activeConnections],
                    ["上传字节数", view.bytesUp],
                    ["下载字节数", view.bytesDown],
                    ["首选节点哈希", view.preferredNodeHash],
                    ["监听错误", view.listenError],
                    ["创建时间", view.createdAt],
                    ["更新时间", view.updatedAt],
                    ["最近切换时间", view.lastSwitchedAt],
                  ] as const).map(([label, value]) => (
                    <div key={label}><dt>{t(label)}</dt><dd>{value}</dd></div>
                  ))}
                </dl>
              </section>

              <section className="platform-drawer-section" aria-labelledby="pinned-port-edit-title">
                <h4 id="pinned-port-edit-title">{t("编辑固定端口")}</h4>
                <form className="pinned-port-label-form" onSubmit={saveLabel}>
                  <label className="field-group">
                    <span>{t("备注")}</span>
                    <Input
                      key={detail.label}
                      name="label"
                      defaultValue={detail.label}
                      placeholder={PINPORT_EMPTY}
                      readOnly={change.isPending}
                      aria-invalid={invalidLabel}
                      aria-describedby={invalidLabel ? "pinned-port-label-error" : undefined}
                      onChange={() => setInvalidLabel(false)}
                    />
                  </label>
                  <Button size="sm" type="submit" disabled={change.isPending}>{t("保存备注")}</Button>
                </form>
                {invalidLabel && (
                  <p id="pinned-port-label-error" className="callout callout-error" role="alert">{t(INVALID_LABEL_KEY)}</p>
                )}
                <label className="pinned-ports-checkbox">
                  <input
                    type="checkbox"
                    checked={detail.force_shared}
                    disabled={change.isPending}
                    onChange={(event) => patch({ field: "force_shared", value: event.currentTarget.checked })}
                  />
                  {t("允许共享出口 IP（force_shared）")}
                </label>
                <div className="pinned-ports-actions">
                  <CopyS5LinkButton id={id} showToast={showS5Toast} />
                  <Button
                    size="sm"
                    variant="secondary"
                    disabled={change.isPending}
                    onClick={() => patch({ field: "enabled", value: !detail.enabled })}
                  >
                    {t(detail.enabled ? "停用" : "启用端口")}
                  </Button>
                  <Button size="sm" variant="danger" disabled={change.isPending} onClick={() => onDelete(detail.port)}>
                    {t("删除固定端口")}
                  </Button>
                </div>
                {mutationError && change.variables?.kind === "patch" && !change.variables.fromRecommendations && (
                  <p className="callout callout-error" role="alert">{mutationError}</p>
                )}
              </section>

              <section className="platform-drawer-section" aria-labelledby="pinned-port-history-title">
                <h4 id="pinned-port-history-title">{t("切换历史")}</h4>
                {view.switchHistory.length === 0 ? <p className="muted">{t("暂无切换记录")}</p> : (
                  <div className="data-table-wrap pinned-port-drawer-table">
                    <table className="data-table" aria-labelledby="pinned-port-history-title">
                      <thead><tr><th scope="col">{t("出口 IP 变更")}</th><th scope="col">{t("切换时间")}</th></tr></thead>
                      <tbody>
                        {view.switchHistory.map(({ fromIP, toIP, at }, index) => (
                          <tr key={index}><td className="mono">{fromIP} → {toIP}</td><td>{at}</td></tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
              </section>

              <section className="platform-drawer-section" aria-labelledby="pinned-port-recommendations-title">
                <h4 id="pinned-port-recommendations-title" ref={recommendationsHeading} tabIndex={-1}>{t("推荐 IP")}</h4>
                <label className="pinned-ports-checkbox">
                  <input
                    type="checkbox"
                    checked={includeOccupied}
                    disabled={change.isPending}
                    onChange={(event) => {
                      setIncludeOccupied(event.currentTarget.checked);
                      setSelectedIP("");
                    }}
                  />
                  {t("包含已占用 IP（force_shared）")}
                </label>
                {sharingHint && (
                  <div className="callout callout-warning pinned-port-sharing-hint">
                    <span id="pinned-port-sharing-hint">{t(sharingHint)}</span>
                    <Button
                      size="sm"
                      variant="secondary"
                      disabled={change.isPending}
                      onClick={() => patch({ field: "force_shared", value: true }, true)}
                    >
                      {t("开启 force_shared")}
                    </Button>
                  </div>
                )}
                {mutationError && change.variables?.kind === "patch" && change.variables.fromRecommendations && (
                  <p className="callout callout-error" role="alert">{mutationError}</p>
                )}
                {recommendations.isPending && <p className="muted" role="status">{t("正在加载推荐 IP…")}</p>}
                {recommendations.isError && <p className="callout callout-error" role="alert">{formatApiErrorMessage(recommendations.error, t)}</p>}
                {recommendations.data && items.length === 0 && <p className="muted">{t("暂无推荐 IP")}</p>}
                {items.length > 0 && (
                  <div className="data-table-wrap pinned-port-drawer-table">
                    <table className="data-table" aria-labelledby="pinned-port-recommendations-title">
                      <thead>
                        <tr>
                          <th scope="col" aria-label={t("选择")} />
                          <th scope="col">IP</th>
                          <th scope="col">{t("国家/地区")}</th>
                          <th scope="col">{t("质量")}</th>
                          <th scope="col">{t("健康节点数")}</th>
                          <th scope="col">{t("标记")}</th>
                        </tr>
                      </thead>
                      <tbody>
                        {items.map((item) => {
                          const { ip, country, quality, healthyNodes } = mapPinportRecommendation(item);
                          const { selectable, hintKey } = canSelectRecommendation(detail, item);
                          const marks = recommendationMarks(item);
                          return (
                            <tr key={ip}>
                              <td>
                                <input
                                  type="radio"
                                  name="pinned-port-target"
                                  aria-label={t("选择 IP {{ip}}", { ip })}
                                  aria-describedby={hintKey ? "pinned-port-sharing-hint" : undefined}
                                  disabled={!selectable || change.isPending}
                                  tabIndex={ip === tabbableIP ? 0 : -1}
                                  checked={selectable && ip === selectedIP}
                                  onChange={() => setSelectedIP(ip)}
                                />
                              </td>
                              <td className="mono">{ip}</td>
                              <td>{country}</td>
                              <td><PinnedPortQualityBadges quality={quality} /></td>
                              <td>{healthyNodes}</td>
                              <td>
                                <div className="pinned-ports-badges">
                                  {marks.map((mark) => <Badge key={mark} variant={mark === "已占用" ? "warning" : "muted"}>{t(mark)}</Badge>)}
                                  {marks.length === 0 && PINPORT_EMPTY}
                                </div>
                              </td>
                            </tr>
                          );
                        })}
                      </tbody>
                    </table>
                  </div>
                )}
                <div className="pinned-ports-actions">
                  <Button
                    size="sm"
                    disabled={!canSwitch || change.isPending}
                    onClick={() => setConfirmSwitch(switchConfirmation(detail.port, detail.ip, selectedIP))}
                  >
                    {t("切换到此 IP")}
                  </Button>
                </div>
              </section>
            </div>
          )}
        </Card>
      </div>
      {confirmSwitch && (
        <PinnedPortConfirmDialog
          title={t("切换 IP")}
          message={t(confirmSwitch.key, confirmSwitch.params)}
          error={change.variables?.kind === "switch" ? mutationError : ""}
          pending={change.isPending}
          confirmLabel={t("确认切换")}
          onCancel={() => {
            setConfirmSwitch(undefined);
            if (change.variables?.kind === "switch") change.reset();
          }}
          onConfirm={() => change.mutate({
            kind: "switch",
            fromIP: confirmSwitch.params.fromIP,
            toIP: confirmSwitch.params.toIP,
          })}
        />
      )}
    </>
  );
}
