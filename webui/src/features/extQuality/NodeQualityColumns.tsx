import { createColumnHelper } from "@tanstack/react-table";
import { Badge } from "../../components/ui/Badge";
import type { NodeSummary } from "../nodes/types";
import { mapNodeQuality } from "./mapping";
import type { NodeQualitySort } from "./nodeQueryParams";

type QualitySortKey = NodeQualitySort["sort_by"];

const col = createColumnHelper<NodeSummary>();
const scoreVariants = { high: "success", medium: "warning", low: "danger", unrated: "muted" } as const;

export function createNodeQualityColumns(
  t: (key: string) => string,
  changeSort: (key: QualitySortKey) => void,
  sortIndicator: (key: QualitySortKey) => string,
) {
  const sortHeader = (key: QualitySortKey, label: string) => () => (
    <button type="button" className="table-sort-btn" onClick={() => changeSort(key)}>
      {t(label)}
      <span>{sortIndicator(key)}</span>
    </button>
  );

  return [
    col.display({
      id: "quality_score",
      header: sortHeader("quality_score", "质量分"),
      cell: ({ row }) => {
        const { scoreDisplay, scoreTier } = mapNodeQuality(row.original);
        return (
          <Badge variant={scoreVariants[scoreTier]}>
            {typeof scoreDisplay === "number" ? scoreDisplay : t(scoreDisplay)}
          </Badge>
        );
      },
    }),
    col.display({
      id: "quality_usage",
      header: sortHeader("quality_usage", "IP 类型"),
      cell: ({ row }) => (
        <>
          {t(mapNodeQuality(row.original).usageKey)}
          {row.original.quality_usage_disputed && <Badge variant="warning">{t("有争议")}</Badge>}
        </>
      ),
    }),
    col.display({
      id: "quality_native",
      header: sortHeader("quality_native", "原生 IP（近似）"),
      cell: ({ row }) => t(mapNodeQuality(row.original).nativeKey),
    }),
  ];
}
