import { Badge } from "../../components/ui/Badge";
import { Card } from "../../components/ui/Card";
import { useI18n } from "../../i18n";
import { mapIpQualityStats, statusKey, statusVariants } from "./mapping";
import type { IpQualityStats, QualityStatus } from "./types";

type Props = {
  stats?: IpQualityStats;
  isError: boolean;
  selectedStatus?: QualityStatus;
  onStatusSelect: (status: QualityStatus) => void;
};

const serviceStates = {
  normal: { variant: "success", label: "服务正常" },
  degraded: { variant: "warning", label: "部分失败" },
  abnormal: { variant: "danger", label: "服务异常" },
} as const;

export function IpQualityStatsCard({ stats, isError, selectedStatus, onStatusSelect }: Props) {
  const { t } = useI18n();
  const view = stats && mapIpQualityStats(stats);
  const service = view?.service;
  const failureCount = service && t("连续失败 {{count}} 次", { count: service.consecutiveFailures });

  return (
    <Card className="ip-quality-stats platform-cards-container">
      <div className="list-card-header ip-quality-stats-header">
        <h3>{t("检测队列")}</h3>
        {service && (
          <Badge
            className="ip-quality-service-status"
            variant={serviceStates[service.state].variant}
            title={service.error ? failureCount + " · " + service.error : failureCount}
          >
            <span>{t(serviceStates[service.state].label)}</span>
            <span>{service.hostname ?? "—"}</span>
            <span>{t("上次健康检查 {{time}}", { time: service.lastHealthAt ?? "—" })}</span>
            {service.state !== "normal" && <span>{failureCount}</span>}
          </Badge>
        )}
      </div>
      {isError && <p className="callout callout-error" role="alert">{t("无法加载检测队列")}</p>}
      {!view && !isError && <p className="muted" role="status">{t("正在加载检测队列…")}</p>}
      {view && (
        <>
          <dl className="ip-quality-metrics">
            <div>
              <dt>{t("等待检测")}</dt>
              <dd>
                {view.queueLength}
                <small>{t("高优先 {{high}} · 健康节点 {{healthy}} · 其他 {{other}}", view.queue)}</small>
              </dd>
            </div>
            <div><dt>{t("检测中")}</dt><dd>{view.inFlight}</dd></div>
            <div><dt>{t("本次启动已完成")}</dt><dd>{view.completed}</dd></div>
            <div><dt>{t("检测失败")}</dt><dd>{view.failed}</dd></div>
          </dl>
          <div className="ip-quality-distribution">
            <div className="ip-quality-distribution-bar" aria-hidden="true">
              {view.distribution.filter(({ count }) => count > 0).map(({ status, percent }) => (
                <Badge
                  key={status}
                  variant={statusVariants[status]}
                  className="ip-quality-distribution-segment"
                  style={{ width: percent + "%" }}
                />
              ))}
            </div>
            <ul className="ip-quality-distribution-legend" aria-label={t("检测状态分布")}>
              {view.distribution.map(({ status, count }, index) => (
                <li key={status}>
                  {index > 0 && <span aria-hidden="true">·</span>}
                  <button
                    type="button"
                    aria-pressed={selectedStatus === status}
                    onClick={() => onStatusSelect(status)}
                  >
                    <Badge variant={statusVariants[status]}>{t(statusKey(status))} {count}</Badge>
                  </button>
                </li>
              ))}
            </ul>
          </div>
        </>
      )}
    </Card>
  );
}
