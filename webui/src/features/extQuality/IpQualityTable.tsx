import { ArrowDown, ArrowUp, ArrowUpDown } from "lucide-react";
import { Link } from "react-router-dom";
import { Badge } from "../../components/ui/Badge";
import { useI18n } from "../../i18n";
import type { IpQualityPageState, IpQualitySortKey } from "./ipQualityPageState";
import { mapIpQualitySummary } from "./mapping";
import { nodesLink } from "./requests";
import type { IpQualitySummary } from "./types";

type Props = {
  rows: IpQualitySummary[];
  sort: IpQualityPageState["sort"];
  onSort: (key: IpQualitySortKey) => void;
  onOpen: (row: IpQualitySummary) => void;
};

const scoreVariants = { high: "success", medium: "warning", low: "danger", unrated: "muted" } as const;
const statusVariants = { ok: "success", insufficient_sources: "warning", failed: "danger", pending: "muted" } as const;

export function IpQualityTable({ rows, sort, onSort, onOpen }: Props) {
  const { t } = useI18n();

  function sortHeader(by: IpQualitySortKey, label: string) {
    const direction = sort.by === by ? sort.order : undefined;
    const Icon = direction === "asc" ? ArrowUp : direction === "desc" ? ArrowDown : ArrowUpDown;
    return (
      <th scope="col" aria-sort={direction === "asc" ? "ascending" : direction === "desc" ? "descending" : undefined}>
        <button type="button" className="table-sort-btn" onClick={() => onSort(by)}>
          {t(label)}
          <Icon size={14} aria-hidden="true" />
        </button>
      </th>
    );
  }

  return (
    <div className="data-table-wrap">
      <table className="data-table ip-quality-table">
        <thead>
          <tr>
            <th scope="col">{t("出口 IP")}</th>
            <th scope="col">{t("状态")}</th>
            {sortHeader("score", "质量分")}
            <th scope="col">{t("IP 类型")}</th>
            <th scope="col">{t("原生 IP（近似）")}</th>
            {sortHeader("country", "国家代码")}
            {sortHeader("asn", "ASN / AS 组织")}
            <th scope="col">{t("黑名单命中数")}</th>
            <th scope="col">{t("有效风险来源数")}</th>
            {sortHeader("checked_at", "检测时间")}
            <th scope="col">{t("查看节点")}</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((row) => {
            const view = mapIpQualitySummary(row);
            return (
              <tr key={view.ip}>
                <td>
                  <button type="button" className="ip-quality-link mono" onClick={() => onOpen(row)}>{view.ip}</button>
                </td>
                <td><Badge variant={statusVariants[view.status]}>{t(view.statusKey)}</Badge></td>
                <td>
                  {view.scoreDisplay === null
                    ? <span className="muted">—</span>
                    : <Badge variant={scoreVariants[view.scoreTier]}>{view.scoreDisplay}</Badge>}
                </td>
                <td>
                  {t(view.usageKey)}
                  {view.usageDisputedKey && (
                    <Badge variant="warning" title={t(view.usageDisputedKey)}>{t("有争议")}</Badge>
                  )}
                </td>
                <td>{t(view.nativeKey)}</td>
                <td>{view.country ?? "—"}</td>
                <td>{view.asnText ?? "—"}</td>
                <td>{view.blacklistHits ?? "—"}</td>
                <td>{view.sourceCount}</td>
                <td>{view.checkedAt ?? "—"}</td>
                <td>
                  <Link className="ip-quality-link" to={nodesLink(view.ip)} aria-label={t("查看 {{ip}} 的节点", { ip: view.ip })}>
                    {t("查看节点")}
                  </Link>
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}
