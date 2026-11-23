import { Badge } from "../../components/ui/Badge";
import { Button } from "../../components/ui/Button";
import { usePinportI18n } from "./i18n/usePinportI18n";
import type { mapPinport } from "./mapping";

const scoreVariants = { high: "success", medium: "warning", low: "danger", unrated: "muted" } as const;

type Props = {
  ports: ReturnType<typeof mapPinport>[];
  selectedIds: ReadonlySet<string>;
  onToggleSelection: (id: string) => void;
  onViewRecommendations: (id: string) => void;
};

export function PinnedPortsTable({ ports, selectedIds, onToggleSelection, onViewRecommendations }: Props) {
  const t = usePinportI18n();

  return (
    <div className="data-table-wrap">
      <table className="data-table pinned-ports-table" aria-labelledby="pinned-ports-list-title">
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
            <th scope="col">{t("上传流量")}</th>
            <th scope="col">{t("下载流量")}</th>
            <th scope="col">{t("备注")}</th>
            <th scope="col">{t("监听错误")}</th>
          </tr>
        </thead>
        <tbody>
          {ports.map((port) => {
            const { scoreDisplay, scoreTier, usageKey, nativeKey } = port.quality;
            return (
              <tr key={port.id} className={port.isDown ? "pinned-ports-row-down" : undefined}>
                <td>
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
                      <Button size="sm" variant="secondary" onClick={() => onViewRecommendations(port.id)}>
                        {t("查看推荐")}
                      </Button>
                    )}
                  </div>
                </td>
                <td className="mono">{port.ip}</td>
                <td>{port.country}</td>
                <td>
                  <div className="pinned-ports-badges">
                    <Badge variant={scoreVariants[scoreTier]}>
                      {typeof scoreDisplay === "number" ? scoreDisplay : t(scoreDisplay)}
                    </Badge>
                    {usageKey !== "未知" && <Badge variant="muted">{t(usageKey)}</Badge>}
                    {nativeKey !== "未知" && <Badge variant="muted">{t(nativeKey)}</Badge>}
                  </div>
                </td>
                <td>{port.healthyNodes}</td>
                <td>{port.activeConnections}</td>
                <td className="pinned-ports-bytes">{port.bytesUp}</td>
                <td className="pinned-ports-bytes">{port.bytesDown}</td>
                <td>{port.label}</td>
                <td>{port.listenError}</td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}
