import { Badge } from "../../components/ui/Badge";
import { Button } from "../../components/ui/Button";
import { usePinportI18n } from "./i18n/usePinportI18n";
import type { mapPinport } from "./mapping";
import { PinnedPortQualityBadges } from "./PinnedPortQualityBadges";

type PortRow = ReturnType<typeof mapPinport>;

type Props = {
  ports: PortRow[];
  selectedIds: ReadonlySet<string>;
  actionsDisabled: boolean;
  onToggleSelection: (id: string) => void;
  onOpen: (id: string, section?: "recommendations") => void;
  onToggleEnabled: (id: string, enabled: boolean) => void;
  onDelete: (id: string, port: number) => void;
};

export function PinnedPortsTable({
  ports, selectedIds, actionsDisabled, onToggleSelection, onOpen, onToggleEnabled, onDelete,
}: Props) {
  const t = usePinportI18n();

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
            <th scope="col">{t("健康节点数")}</th>
            <th scope="col">{t("当前连接数")}</th>
            <th scope="col">{t("上传字节数")}</th>
            <th scope="col">{t("下载字节数")}</th>
            <th scope="col">{t("备注")}</th>
            <th scope="col">{t("监听错误")}</th>
            <th scope="col">{t("操作")}</th>
          </tr>
        </thead>
        <tbody>
          {ports.map((port) => (
            <tr
              key={port.id}
              className={port.isDown ? "pinned-ports-row-down" : undefined}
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
                  {port.isDown && (
                    <Button
                      size="sm"
                      variant="secondary"
                      disabled={actionsDisabled}
                      onClick={(event) => {
                        event.stopPropagation();
                        onOpen(port.id, "recommendations");
                      }}
                    >
                      {t("查看推荐")}
                    </Button>
                  )}
                </div>
              </td>
              <td className="mono">{port.ip}</td>
              <td>{port.country}</td>
              <td><PinnedPortQualityBadges quality={port.quality} /></td>
              <td>{port.healthyNodes}</td>
              <td>{port.activeConnections}</td>
              <td className="pinned-ports-bytes">{port.bytesUp}</td>
              <td className="pinned-ports-bytes">{port.bytesDown}</td>
              <td>{port.label}</td>
              <td>{port.listenError}</td>
              <td onClick={(event) => event.stopPropagation()}>
                <div className="pinned-ports-actions pinned-port-row-actions">
                  <Button size="sm" variant="ghost" disabled={actionsDisabled} onClick={() => onOpen(port.id)}>
                    {t("详情")}
                  </Button>
                  <Button
                    size="sm"
                    variant="secondary"
                    disabled={actionsDisabled}
                    onClick={() => onToggleEnabled(port.id, !port.enabled)}
                  >
                    {t(port.enabled ? "停用" : "启用端口")}
                  </Button>
                  <Button size="sm" variant="danger" disabled={actionsDisabled} onClick={() => onDelete(port.id, port.port)}>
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
