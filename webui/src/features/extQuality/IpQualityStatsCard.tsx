import { Badge } from "../../components/ui/Badge";
import { Card } from "../../components/ui/Card";
import { useI18n } from "../../i18n";
import { mapIpQualityStats, statusKey } from "./mapping";
import { QUALITY_STATUSES } from "./types";
import type { IpQualityStats } from "./types";

export function IpQualityStatsCard({ stats, isError }: { stats?: IpQualityStats; isError: boolean }) {
  const { t } = useI18n();
  const view = stats && mapIpQualityStats(stats);

  return (
    <Card className="ip-quality-stats platform-cards-container">
      <div className="list-card-header"><h3>{t("检测队列")}</h3></div>
      {isError && <p className="callout callout-error" role="alert">{t("无法加载检测队列")}</p>}
      {!view && !isError && <p className="muted" role="status">{t("正在加载检测队列…")}</p>}
      {view && (
        <>
          <dl className="ip-quality-metrics">
            <div><dt>{t("等待检测数")}</dt><dd>{view.queueLength}</dd></div>
            <div><dt>{t("检测中")}</dt><dd>{view.inFlight}</dd></div>
            <div><dt>{t("本次启动已完成")}</dt><dd>{view.completed}</dd></div>
          </dl>
          <div className="ip-quality-stats-breakdown">
            <section>
              <h4>{t("队列优先级")}</h4>
              <dl>
                <div><dt>{t("高优先级")}</dt><dd>{view.queue.high}</dd></div>
                <div><dt>{t("健康节点")}</dt><dd>{view.queue.healthy}</dd></div>
                <div><dt>{t("其他")}</dt><dd>{view.queue.other}</dd></div>
              </dl>
            </section>
            <section>
              <h4>{t("状态")}</h4>
              <dl>
                {QUALITY_STATUSES.map((status) => (
                  <div key={status}><dt>{t(statusKey(status))}</dt><dd>{view.statusCounts[status] ?? 0}</dd></div>
                ))}
              </dl>
            </section>
            <section className="ip-quality-service">
              <h4>{t("检测服务")}</h4>
              <div className="ip-quality-service-status">
                {view.service.healthy === null ? <span className="muted">—</span> : (
                  <Badge variant={view.service.healthy ? "success" : "danger"}>
                    {t(view.service.healthy ? "服务正常" : "服务异常")}
                  </Badge>
                )}
                <span className="muted">{t("连续失败 {{count}} 次", { count: view.service.consecutiveFailures })}</span>
              </div>
            </section>
          </div>
        </>
      )}
    </Card>
  );
}
