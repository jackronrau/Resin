import { createColumnHelper } from "@tanstack/react-table";
import { Fragment } from "react";
import { Link } from "react-router-dom";
import { Badge } from "../../components/ui/Badge";
import type { NodeSummary } from "../nodes/types";
import { mapNodeQuality } from "./mapping";
import type { NodeQualitySort } from "./nodeQueryParams";
import { usageNativeText } from "./qualityText";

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
        <span style={{ whiteSpace: "nowrap" }}>
          {usageNativeText(t, mapNodeQuality(row.original))}
          {row.original.quality_usage_disputed && <> <Badge variant="warning">{t("有争议")}</Badge></>}
        </span>
      ),
    }),
    col.display({
      id: "pinned_ports",
      header: () => t("绑定端口"),
      cell: ({ row }) => {
        const ports = row.original.pinned_ports;
        if (ports.length === 0) return "—";
        return ports.map((port, index) => (
          <Fragment key={port}>
            {index > 0 && ", "}
            <Link to={`/pinned-ports?port=${port}`} onClick={(event) => event.stopPropagation()}>
              <Badge>{port}</Badge>
            </Link>
          </Fragment>
        ));
      },
    }),
  ];
}
