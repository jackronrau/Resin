import { useState } from "react";
import type { FormEvent } from "react";
import { Eraser } from "lucide-react";
import { Button } from "../../components/ui/Button";
import { Input } from "../../components/ui/Input";
import { Select } from "../../components/ui/Select";
import { useI18n } from "../../i18n";
import type { IpQualityFilters as Filters } from "./ipQualityPageState";
import { statusKey, usageKey } from "./mapping";
import { QUALITY_STATUSES, QUALITY_USAGES } from "./types";
import type { QualityStatus } from "./types";
import "./qualityFilters.css";

type Props = {
  status?: QualityStatus;
  onStatusChange: (status: QualityStatus | undefined) => void;
  onApply: (filters: Filters) => void;
};

export function IpQualityFilters({ status, onStatusChange, onApply }: Props) {
  const { t } = useI18n();
  const [minScore, setMinScore] = useState<number>();
  const [maxScore, setMaxScore] = useState<number>();

  function apply(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = new FormData(event.currentTarget);
    const usages = form.getAll("usage");
    const native = form.get("native");
    const country = String(form.get("country"));
    const asn = form.get("asn");

    onApply({
      min_score: minScore,
      max_score: maxScore,
      usage: QUALITY_USAGES.filter((usage) => usages.includes(usage)),
      native: native === "" ? undefined : native === "true",
      country: country || undefined,
      asn: asn ? Number(asn) : undefined,
      status,
    });
  }

  function reset() {
    setMinScore(undefined);
    setMaxScore(undefined);
    onStatusChange(undefined);
    onApply({});
  }

  return (
    <form className="quality-filters" aria-label={t("IP 质量筛选")} onSubmit={apply} onReset={reset}>
      <label className="quality-filter">
        {t("最低质量分")}
        <Input
          type="number" min={0} max={maxScore ?? 100} step={1} value={minScore ?? ""}
          onChange={(event) => setMinScore(event.target.value === "" ? undefined : event.target.valueAsNumber)}
        />
      </label>
      <label className="quality-filter">
        {t("最高质量分")}
        <Input
          type="number" min={minScore ?? 0} max={100} step={1} value={maxScore ?? ""}
          onChange={(event) => setMaxScore(event.target.value === "" ? undefined : event.target.valueAsNumber)}
        />
      </label>
      <label className="quality-filter">
        {t("原生 IP")}
        <Select name="native">
          <option value="">{t("全部")}</option>
          <option value="true">{t("原生")}</option>
          <option value="false">{t("非原生")}</option>
        </Select>
      </label>
      <label className="quality-filter">
        {t("国家代码")}
        <Input name="country" pattern="[A-Za-z]{2}" maxLength={2} placeholder="US" />
      </label>
      <label className="quality-filter">
        ASN
        <Input name="asn" type="number" min={1} max={4294967295} step={1} />
      </label>
      <label className="quality-filter">
        {t("状态")}
        <Select
          name="status"
          value={status ?? ""}
          onChange={(event) => onStatusChange(QUALITY_STATUSES.find((value) => value === event.target.value))}
        >
          <option value="">{t("全部")}</option>
          {QUALITY_STATUSES.map((status) => <option key={status} value={status}>{t(statusKey(status))}</option>)}
        </Select>
      </label>
      <fieldset className="quality-filter quality-filter-usage">
        <legend>{t("IP 类型")}</legend>
        <div className="checkbox-group">
          {QUALITY_USAGES.map((usage) => (
            <label className="checkbox-line" key={usage}>
              <input type="checkbox" name="usage" value={usage} />
              {t(usageKey(usage))}
            </label>
          ))}
        </div>
      </fieldset>
      <div className="quality-filter-actions">
        <Button type="submit" size="sm" variant="secondary">{t("应用")}</Button>
        <Button type="reset" size="sm" variant="secondary">
          <Eraser size={16} aria-hidden="true" />
          {t("重置")}
        </Button>
      </div>
    </form>
  );
}
