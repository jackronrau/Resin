import { AlertTriangle } from "lucide-react";
import { Badge } from "../../components/ui/Badge";
import { Button } from "../../components/ui/Button";
import { useI18n } from "../../i18n";
import { CopyS5LinkButton } from "./CopyS5LinkButton";
import { PINPORT_HEALTHY_COLUMN } from "./i18n";
import type { mapPinport } from "./mapping";
import { PinnedPortQualityBadges } from "./PinnedPortQualityBadges";
import { formatRegion } from "./region";
import type { S5Toast } from "./useS5Toasts";

type PortRow = ReturnType<typeof mapPinport>;

type Props = {
  ports: PortRow[];
  selectedIds: ReadonlySet<string>;
  actionsDisabled: boolean;
  onToggleSelection: (id: string) => void;
  onOpen: (id: string, section?: "recommendations") => void;
  onToggleEnabled: (id: string, enabled: boolean) => void;
  onDelete: (id: string, port: number) => void;
  showS5Toast: (toast: S5Toast) => void;
};

export function PinnedPortsTable({
  ports, selectedIds, actionsDisabled, onToggleSelection, onOpen, onToggleEnabled, onDelete, showS5Toast,
}: Props) {
  const { locale, t } = useI18n();

  return (
    <div className="data-table-wrap">
      <table
        className="data-table pinned-ports-table"
        aria-labelledby="pinned-ports-list-title"
        data-actions-disabled={actionsDisabled || undefined}
      >
        <thead>
          <tr>
            <th scope="col" aria-label={t("选择")} />
            <th scope="col">{t("端口")}</th>
            <th scope="col">{t("状态")}</th>
            <th scope="col">{t("出口 IP")}</th>
            <th scope="col">{t("国家/地区")}</th>
            <th scope="col">{t("质量")}</th>
            <th scope="col">{PINPORT_HEALTHY_COLUMN[locale]}</th>
            <th scope="col">{t("连接数")}</th>
            <th scope="col">{t("流量")}</th>
            <th scope="col">{t("备注")}</th>
            <th scope="col">{t("操作")}</th>
          </tr>
        </thead>
        <tbody>
          {ports.map((port) => (
            <tr
              key={port.id}
              data-status={port.status}
              onClick={actionsDisabled ? undefined : () => onOpen(port.id)}
            >
              <td onClick={(event) => event.stopPropagation()}>
                <input
                  type="checkbox"
                  aria-label={t("选择端口 {{port}}", { port: port.port })}
                  checked={selectedIds.has(port.id)}
                  onChange={() => onToggleSelection(port.id)}
                />
              </td>
              <td className="mono">{port.port}</td>
              <td>
                <div className="pinned-ports-badges">
                  <Badge variant={port.statusVariant}>{t(port.statusKey)}</Badge>
                  {port.hasListenError && (
                    <span className="pinned-port-listen-warning" role="img" title={port.listenError} aria-label={port.listenError}>
                      <AlertTriangle size={16} aria-hidden="true" />
                    </span>
                  )}
                </div>
              </td>
              <td className="mono">{port.ip}</td>
              <td>{formatRegion(port.country)}</td>
              <td><PinnedPortQualityBadges quality={port.quality} /></td>
              <td>{port.healthyNodes}</td>
              <td>{port.activeConnections}</td>
              <td>{port.traffic}</td>
              <td>{port.label}</td>
              <td onClick={(event) => event.stopPropagation()}>
                <div className="subscriptions-row-actions">
                  <Button size="sm" variant="ghost" disabled={actionsDisabled} onClick={() => onOpen(port.id)}>
                    {t("详情")}
                  </Button>
                  {port.isDown && (
                    <Button
                      size="sm"
                      variant="ghost"
                      className="pinned-port-view-recommendations"
                      disabled={actionsDisabled}
                      onClick={() => onOpen(port.id, "recommendations")}
                    >
                      {t("查看推荐")}
                    </Button>
                  )}
                  <CopyS5LinkButton id={port.id} showToast={showS5Toast} />
                  <Button
                    size="sm"
                    variant="ghost"
                    disabled={actionsDisabled}
                    onClick={() => onToggleEnabled(port.id, !port.enabled)}
                  >
                    {t(port.enabled ? "停用" : "启用端口")}
                  </Button>
                  <Button
                    size="sm"
                    variant="ghost"
                    className="pinned-port-delete-action"
                    disabled={actionsDisabled}
                    onClick={() => onDelete(port.id, port.port)}
                  >
                    {t("删除")}
                  </Button>
                </div>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
