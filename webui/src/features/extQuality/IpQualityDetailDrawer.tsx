import { useEffect, useRef } from "react";
import type { KeyboardEvent } from "react";
import { X } from "lucide-react";
import { Button } from "../../components/ui/Button";
import { Card } from "../../components/ui/Card";
import { useI18n } from "../../i18n";
import { NodeS5Actions } from "../extPinport/NodeS5Actions";
import { mapIpQualityDetail } from "./mapping";
import type { IpQualityDetail } from "./types";

type Props = {
  ip: string;
  detail?: IpQualityDetail;
  isError: boolean;
  isRecheckPending: boolean;
  isRecheckDisabled: boolean;
  onClose: () => void;
  onRecheck: () => void;
};

export function IpQualityDetailDrawer({
  ip, detail, isError, isRecheckPending, isRecheckDisabled, onClose, onRecheck,
}: Props) {
  const { t } = useI18n();
  const dialog = useRef<HTMLDivElement>(null);
  const view = detail && mapIpQualityDetail(detail);

  useEffect(() => {
    const trigger = document.activeElement;
    dialog.current?.querySelector<HTMLButtonElement>("[data-close-drawer]")?.focus();
    return () => {
      if (trigger instanceof HTMLElement) trigger.focus();
    };
  }, []);

  function handleKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    if (event.key === "Escape") {
      onClose();
      return;
    }
    if (event.key !== "Tab") return;

    const controls = event.currentTarget.querySelectorAll<HTMLElement>(
      "a[href], button:not(:disabled), input:not(:disabled), summary",
    );
    const first = controls[0];
    const last = controls[controls.length - 1];
    if (event.target === (event.shiftKey ? first : last)) {
      event.preventDefault();
      (event.shiftKey ? last : first).focus();
    }
  }

  return (
    <div
      ref={dialog}
      className="drawer-overlay"
      role="dialog"
      aria-modal="true"
      aria-labelledby="ip-quality-detail-title"
      onClick={(event) => {
        if (event.target === event.currentTarget) onClose();
      }}
      onKeyDown={handleKeyDown}
    >
      <Card className="drawer-panel ip-quality-drawer">
        <div className="drawer-header">
          <div>
            <h3 id="ip-quality-detail-title">{t("IP 质量详情")}</h3>
            <p className="mono">{ip}</p>
            {view && <p className="ip-quality-checked-at">{t("检测时间")} {view.checkedAt ?? "—"}</p>}
          </div>
          <div className="drawer-header-actions">
            <Button
              variant="secondary" size="sm" aria-disabled={isRecheckDisabled}
              onClick={() => { if (!isRecheckDisabled) onRecheck(); }}
            >
              {t("重新检测")}
            </Button>
            <Button data-close-drawer variant="ghost" size="sm" aria-label={t("关闭详情面板")} onClick={onClose}>
              <X size={16} />
            </Button>
          </div>
        </div>
        {isRecheckPending && <p className="muted" role="status">{t("等待重测结果…")}</p>}
        {isError && <p className="callout callout-error" role="alert">{t("无法加载 IP 质量详情")}</p>}
        {!view && !isError && <p className="muted" role="status">{t("正在加载 IP 质量详情…")}</p>}
        <div className="platform-drawer-layout">
          {view && (
            <>
              <section className="platform-drawer-section">
                <h4>{t("检测摘要")}</h4>
                <dl className="ip-quality-detail-fields">
                  <div><dt>{t("风险分")}</dt><dd>{view.checkSummary.risk}</dd></div>
                  <div><dt>{t("风险等级")}</dt><dd>{view.checkSummary.riskLevel}</dd></div>
                  <div><dt>{t("信任分")}</dt><dd>{view.checkSummary.trust}</dd></div>
                  <div><dt>{t("判定")}</dt><dd>{view.checkSummary.verdict}</dd></div>
                </dl>
              </section>
              <section className="platform-drawer-section">
                <h4>{t("检测来源")}</h4>
                {view.sourceRows.length ? (
                  <ul className="ip-quality-source-rows" role="list">
                    {view.sourceRows.map(({ source, ok, status, latency, via, error }) => (
                      <li key={source}>
                        <h5>{source}</h5>
                        <dl className="ip-quality-detail-fields">
                          <div><dt>{t("结果")}</dt><dd>{t(ok ? "成功" : "失败")}</dd></div>
                          <div><dt>{t("HTTP 状态")}</dt><dd>{status}</dd></div>
                          <div><dt>{t("耗时")}</dt><dd>{latency}</dd></div>
                          <div><dt>{t("访问方式")}</dt><dd>{via}</dd></div>
                          <div className="ip-quality-source-error"><dt>{t("错误")}</dt><dd>{error}</dd></div>
                        </dl>
                      </li>
                    ))}
                  </ul>
                ) : <p className="muted">—</p>}
              </section>
              <section className="platform-drawer-section ip-quality-raw">
                <h4>{t("原始检测数据")}</h4>
                {view.rawJson === null ? <p className="muted">—</p> : (
                  <details>
                    <summary>JSON</summary>
                    <pre>{view.rawJson}</pre>
                  </details>
                )}
              </section>
            </>
          )}
          <NodeS5Actions ip={ip} />
        </div>
      </Card>
    </div>
  );
}
