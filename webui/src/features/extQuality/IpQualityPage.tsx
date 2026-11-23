import { queryOptions, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { Card } from "../../components/ui/Card";
import { OffsetPagination } from "../../components/ui/OffsetPagination";
import { ToastContainer } from "../../components/ui/Toast";
import { useToast } from "../../hooks/useToast";
import { useI18n } from "../../i18n";
import { readPageSize, savePageSize } from "../../lib/page-size";
import { ipQualityApi } from "./api";
import { IpQualityDetailDrawer } from "./IpQualityDetailDrawer";
import { IpQualityFilters } from "./IpQualityFilters";
import { IpQualityStatsCard } from "./IpQualityStatsCard";
import { IpQualityTable } from "./IpQualityTable";
import { initIpQualityPageState, setFilter, setPage, setPageSize, setStatusFilter, toListParams, toggleSort } from "./ipQualityPageState";
import { isRecheckSettled, runRecheck } from "./recheck";
import type { RecheckBaseline } from "./recheck";
import type { IpQualitySummary, QualityStatus } from "./types";
import "./ipQualityPage.css";

const PAGE_SIZE_KEY = "ext-ip-quality";
const PAGE_SIZES = [20, 50, 100] as const;
const LIST_KEY = ["ext-ip-quality", "list"] as const;
const STATS_KEY = ["ext-ip-quality", "stats"] as const;
const STATS_INTERVAL_MS = 10_000;
const RECHECK_INTERVAL_MS = 2_000;
const RECHECK_TIMEOUT_MS = 120_000;

type PendingRecheck = { baseline: RecheckBaseline; deadline: number };

function detailOptions(ip: string) {
  return queryOptions({
    queryKey: ["ext-ip-quality", "detail", ip],
    queryFn: () => ipQualityApi.detail(ip),
    staleTime: 0,
    retry: false,
  });
}

export function IpQualityPage() {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const { toasts, showToast, dismissToast } = useToast();
  const [listState, setListState] = useState(() => initIpQualityPageState(readPageSize(PAGE_SIZE_KEY, PAGE_SIZES, 20)));
  const [draftStatus, setDraftStatus] = useState<QualityStatus>();
  const [selectedRow, setSelectedRow] = useState<IpQualitySummary>();
  const [pendingRechecks, setPendingRechecks] = useState(() => new Map<string, PendingRecheck>());

  const params = toListParams(listState);
  const listQuery = useQuery({ queryKey: [...LIST_KEY, params.toString()], queryFn: () => ipQualityApi.list(params) });
  const statsQuery = useQuery({
    queryKey: STATS_KEY,
    queryFn: ipQualityApi.stats,
    refetchInterval: STATS_INTERVAL_MS,
  });
  const detailQuery = useQuery({ ...detailOptions(selectedRow?.ip ?? ""), enabled: selectedRow !== undefined });

  const recheckMutation = useMutation({
    mutationFn: async (row: IpQualitySummary) => {
      const { ip } = row;
      const listRow = listQuery.data?.items.find((item) => item.ip === ip) ?? row;
      const detail = queryClient.getQueryData(detailOptions(ip).queryKey);
      const latest = detail && detail.updated_at_ns >= listRow.updated_at_ns ? detail : listRow;
      const { checked_at_ns, updated_at_ns } = latest;
      const result = await runRecheck(ipQualityApi, ip);
      return { result, baseline: { checked_at_ns, updated_at_ns } };
    },
    onSuccess: ({ result, baseline }, { ip }) => {
      if (result === "accepted") {
        const pending = { baseline, deadline: Date.now() + RECHECK_TIMEOUT_MS };
        setPendingRechecks((current) => new Map(current).set(ip, pending));
        showToast("success", "重测已入队");
      } else {
        showToast("error", result === "not_found" ? "未知的出口 IP" : "无法提交重测");
      }
    },
  });

  useEffect(() => {
    if (pendingRechecks.size === 0) return;

    let active = true;
    const fetching = new Set<string>();
    const removePending = (ip: string, pending: PendingRecheck) => {
      setPendingRechecks((current) => {
        if (current.get(ip) !== pending) return current;
        const next = new Map(current);
        next.delete(ip);
        return next;
      });
    };

    const interval = window.setInterval(() => {
      void queryClient.refetchQueries({ queryKey: LIST_KEY, type: "active" }, { cancelRefetch: false });
      void queryClient.refetchQueries({ queryKey: STATS_KEY, type: "active" }, { cancelRefetch: false });

      for (const [ip, pending] of pendingRechecks) {
        if (Date.now() >= pending.deadline) {
          removePending(ip, pending);
          showToast("error", t("等待重测结果超时（{{ip}}）", { ip }));
          continue;
        }
        if (fetching.has(ip)) continue;
        fetching.add(ip);

        void queryClient.fetchQuery(detailOptions(ip)).then((after) => {
          if (active && isRecheckSettled(pending.baseline, after)) {
            removePending(ip, pending);
            // These may have been fetched before the new detail was available.
            void queryClient.invalidateQueries({ queryKey: LIST_KEY });
            void queryClient.invalidateQueries({ queryKey: STATS_KEY });
          }
        }).catch(() => {
          // A failed detail request can be retried on the next tick.
        }).finally(() => fetching.delete(ip));
      }
    }, RECHECK_INTERVAL_MS);

    return () => {
      active = false;
      window.clearInterval(interval);
    };
  }, [pendingRechecks, queryClient, showToast, t]);

  const rows = listQuery.data?.items ?? [];
  const total = listQuery.data?.total ?? 0;
  const page = listState.offset / listState.limit;
  const totalPages = Math.max(1, Math.ceil(total / listState.limit));
  if (listQuery.data && page >= totalPages) {
    setListState(setPage(listState, totalPages - 1));
  }

  const isRecheckPending = selectedRow !== undefined && pendingRechecks.has(selectedRow.ip);

  return (
    <section className="ip-quality-page">
      <header className="module-header">
        <div>
          <h2>{t("IP 质量")}</h2>
          <p className="module-description">{t("查看出口 IP 的质量评分、类型与检测进度。")}</p>
        </div>
      </header>
      <IpQualityStatsCard
        stats={statsQuery.data}
        isError={statsQuery.isError}
        selectedStatus={listState.filters.status}
        onStatusSelect={(status) => {
          setDraftStatus(status);
          setListState((state) => setStatusFilter(state, status));
        }}
      />
      <Card className="filter-card platform-list-card platform-directory-card">
        <IpQualityFilters
          status={draftStatus}
          onStatusChange={setDraftStatus}
          onApply={(filters) => setListState((state) => setFilter(state, filters))}
        />
      </Card>
      <Card className="ip-quality-list platform-cards-container subscriptions-table-card">
        <div className="list-card-header">
          <div>
            <h3>{t("IP 列表")}</h3>
            <p>{t("共 {{total}} 个出口 IP", { total })}</p>
          </div>
        </div>
        {listQuery.isPending && <p className="muted" role="status">{t("正在加载 IP 质量记录…")}</p>}
        {listQuery.isError && <p className="callout callout-error" role="alert">{t("无法加载 IP 质量记录")}</p>}
        {listQuery.data && !rows.length && <p className="empty-box">{t("暂无 IP 质量记录")}</p>}
        <IpQualityTable
          rows={rows} sort={listState.sort} onOpen={setSelectedRow}
          onSort={(key) => setListState((state) => toggleSort(state, key))}
        />
        <OffsetPagination
          page={page}
          totalPages={totalPages}
          totalItems={total}
          pageSize={listState.limit}
          pageSizeOptions={PAGE_SIZES}
          disabled={listQuery.isPending}
          onPageChange={(next) => setListState((state) => setPage(state, next))}
          onPageSizeChange={(next) => {
            savePageSize(PAGE_SIZE_KEY, next);
            setListState((state) => setPageSize(state, next));
          }}
        />
      </Card>
      <ToastContainer toasts={toasts} onDismiss={dismissToast} />
      {selectedRow && (
        <IpQualityDetailDrawer
          ip={selectedRow.ip}
          detail={detailQuery.data}
          isError={detailQuery.isError}
          isRecheckPending={isRecheckPending}
          isRecheckDisabled={recheckMutation.isPending || isRecheckPending}
          onClose={() => setSelectedRow(undefined)}
          onRecheck={() => recheckMutation.mutate(selectedRow)}
        />
      )}
    </section>
  );
}
