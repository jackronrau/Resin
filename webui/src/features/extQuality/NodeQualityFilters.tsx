import { Button } from "../../components/ui/Button";
import { Input } from "../../components/ui/Input";
import { Select } from "../../components/ui/Select";
import { useI18n } from "../../i18n";
import { usageKey } from "./mapping";
import type { NodeQualityFilters as QualityFilters } from "./nodeQueryParams";
import { QUALITY_USAGES } from "./types";
import "./qualityFilters.css";

type Props = {
  draft: QualityFilters;
  onChange: (draft: QualityFilters) => void;
  onApply: () => void;
};

export function NodeQualityFilters({ draft, onChange, onApply }: Props) {
  const { t } = useI18n();

  return (
    <form
      className="quality-filters node-quality-filters"
      aria-label={t("节点 IP 质量")}
      onSubmit={(event) => {
        event.preventDefault();
        onApply();
      }}
    >
      <label className="quality-filter">
        {t("最低质量分")}
        <Input
          type="number"
          min={0}
          max={Math.min(draft.maxScore ?? 100, 100)}
          step={1}
          value={draft.minScore ?? ""}
          onChange={(event) => onChange({ ...draft, minScore: event.target.value === "" ? undefined : event.target.valueAsNumber })}
        />
      </label>
      <label className="quality-filter">
        {t("最高质量分")}
        <Input
          type="number"
          min={Math.max(draft.minScore ?? 0, 0)}
          max={100}
          step={1}
          value={draft.maxScore ?? ""}
          onChange={(event) => onChange({ ...draft, maxScore: event.target.value === "" ? undefined : event.target.valueAsNumber })}
        />
      </label>
      <label className="quality-filter">
        {t("原生 IP（近似）")}
        <Select
          value={draft.native === undefined ? "" : String(draft.native)}
          onChange={(event) => {
            const value = event.target.value;
            onChange({ ...draft, native: value === "" ? undefined : value === "true" });
          }}
        >
          <option value="">{t("全部")}</option>
          <option value="true">{t("近似原生")}</option>
          <option value="false">{t("近似非原生")}</option>
        </Select>
      </label>
      <label className="quality-filter">
        {t("绑定端口")}
        <Select
          value={draft.pinned === undefined ? "" : String(draft.pinned)}
          onChange={(event) => {
            const value = event.target.value;
            onChange({ ...draft, pinned: value === "" ? undefined : value === "true" });
          }}
        >
          <option value="">{t("全部")}</option>
          <option value="true">{t("已绑定")}</option>
          <option value="false">{t("未绑定")}</option>
        </Select>
      </label>
      <fieldset className="quality-filter quality-filter-usage">
        <legend>{t("IP 类型")}</legend>
        <div className="checkbox-group">
          {QUALITY_USAGES.map((usage) => (
            <label className="checkbox-line" key={usage}>
              <input
                type="checkbox"
                checked={draft.usage?.includes(usage) ?? false}
                onChange={(event) => {
                  const checked = event.target.checked;
                  onChange({
                    ...draft,
                    usage: QUALITY_USAGES.filter((value) => value === usage ? checked : draft.usage?.includes(value)),
                  });
                }}
              />
              {t(usageKey(usage))}
            </label>
          ))}
        </div>
      </fieldset>
      <div className="quality-filter-actions">
        <Button type="submit" size="sm" variant="secondary">{t("应用质量筛选")}</Button>
      </div>
    </form>
  );
}
