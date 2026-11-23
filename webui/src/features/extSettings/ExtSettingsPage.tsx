import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import type { FormEvent } from "react";
import { Button } from "../../components/ui/Button";
import { Card } from "../../components/ui/Card";
import { Input } from "../../components/ui/Input";
import { Switch } from "../../components/ui/Switch";
import { Textarea } from "../../components/ui/Textarea";
import { ToastContainer } from "../../components/ui/Toast";
import { useToast } from "../../hooks/useToast";
import { useI18n } from "../../i18n";
import { ApiError } from "../../lib/api-client";
import { extConfigApi } from "./api";
import { allowlistEntries, configToForm, formToPatch, mapFieldError, parseBackendError } from "./form";
import type { FormError, FormField, FormValues } from "./form";
import { settingsTranslator, SOURCE_LABELS, translateFieldMessage } from "./i18n";
import { SOURCE_NAMES } from "./types";
import type { Config, SourceConfig, SourceName } from "./types";
import { validateForm } from "./validation";
import "./extSettingsPage.css";

const CONFIG_KEY = ["ext-config"] as const;

type Draft = { baseline: Config; values: FormValues };
type TextOption = Exclude<keyof FormValues, "ipquality_sources" | "pinport_exclude_from_pool" | "pinport_client_allowlist">;

function errorId(field: FormField) {
  return `ext-settings-${field}-error`;
}

function errorAttributes(field: FormField, errors: string[], helpId?: string) {
  return {
    "aria-invalid": errors.length > 0 || undefined,
    "aria-describedby": [helpId, errors.length > 0 && errorId(field)].filter(Boolean).join(" ") || undefined,
  };
}

function FieldMessages({ field, errors }: { field: FormField; errors: string[] }) {
  if (!errors.length) return null;
  return (
    <div className="field-error" id={errorId(field)} role="alert">
      {errors.map((message) => <p key={message}>{message}</p>)}
    </div>
  );
}

type TextFieldProps = {
  field: TextOption;
  label: string;
  value: string;
  onChange: (value: string) => void;
  errors: string[];
  help?: string;
  numeric?: boolean;
};

function TextField({ field, label, value, onChange, errors, help, numeric }: TextFieldProps) {
  const id = `ext-settings-${field}`;
  const helpId = help ? `${id}-help` : undefined;
  return (
    <div className="field-group">
      <label className="field-label" htmlFor={id}>{label}</label>
      <Input
        id={id}
        type={numeric ? "number" : "text"}
        value={value}
        onChange={(event) => onChange(event.target.value)}
        invalid={errors.length > 0}
        spellCheck={false}
        {...errorAttributes(field, errors, helpId)}
      />
      {help && <p className="muted ext-settings-help" id={helpId}>{help}</p>}
      <FieldMessages field={field} errors={errors} />
    </div>
  );
}

export function ExtSettingsPage() {
  const { isEnglish } = useI18n();
  const t = settingsTranslator(isEnglish);
  const queryClient = useQueryClient();
  const { toasts, showToast, dismissToast } = useToast();
  const [draft, setDraft] = useState<Draft | null>(null);
  const [errors, setErrors] = useState<FormError[]>([]);

  const configQuery = useQuery({
    queryKey: CONFIG_KEY,
    queryFn: ({ signal }) => extConfigApi.get(signal),
  });
  const save = useMutation({
    mutationFn: extConfigApi.patch,
    onSuccess: async (config) => {
      await queryClient.cancelQueries({ queryKey: CONFIG_KEY });
      queryClient.setQueryData(CONFIG_KEY, config);
      setDraft(null);
      setErrors([]);
      showToast("success", t("扩展设置已保存。"));
    },
    onError: (error) => {
      if (error instanceof ApiError && error.message) {
        const parsed = error.status === 400 ? parseBackendError(error.message) : { field: null, message: error.message };
        setErrors([mapFieldError(parsed)]);
        return;
      }
      setErrors([{ field: null, message: "" }]);
    },
  });

  const snapshot = configQuery.data;
  const values = draft?.values ?? (snapshot && configToForm(snapshot));

  function update(field: FormField, apply: (values: FormValues) => FormValues) {
    setDraft((current) => {
      if (current) return { ...current, values: apply(current.values) };
      return snapshot ? { baseline: snapshot, values: apply(configToForm(snapshot)) } : null;
    });
    setErrors((current) => current.filter((error) => (
      error.field && error.field !== field
      && !(field === "pinport_port_start" && error.field === "pinport_port_end"
        && error.message === "must be greater than or equal to pinport_port_start")
    )));
  }

  function updateSource<K extends keyof SourceConfig>(name: SourceName, key: K, value: SourceConfig[K]) {
    update(`ipquality_sources.${name}.${key}`, (current) => ({
      ...current,
      ipquality_sources: {
        ...current.ipquality_sources,
        [name]: { ...current.ipquality_sources[name], [key]: value },
      },
    }));
  }

  function reset(event?: FormEvent<HTMLFormElement>) {
    event?.preventDefault();
    setDraft(null);
    setErrors([]);
  }

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!values || !snapshot || save.isPending) return;
    const issues = validateForm(values).map(mapFieldError);
    setErrors(issues);
    if (issues.length) return;
    const patch = formToPatch(values, draft?.baseline ?? snapshot);
    if (Object.keys(patch).length) save.mutate(patch);
    else reset();
  }

  const allowlist = allowlistEntries(values?.pinport_client_allowlist ?? "");
  function messages(field: FormField | null) {
    return errors.filter((error) => error.field === field).map((error) => {
      const message = error.message ? translateFieldMessage(t, error.message) : t("无法保存扩展设置。");
      const line = error.allowlistIndex === undefined ? undefined : allowlist[error.allowlistIndex]?.line;
      return line === undefined ? message : t("第 {{line}} 行：{{message}}", { line, message });
    });
  }

  function textField(field: TextOption, label: string, options: Pick<TextFieldProps, "help" | "numeric"> = {}) {
    if (!values) return null;
    return (
      <TextField
        field={field}
        label={label}
        value={values[field]}
        onChange={(value) => update(field, (current) => ({ ...current, [field]: value }))}
        errors={messages(field)}
        {...options}
      />
    );
  }

  const formErrors = messages(null);
  const poolErrors = messages("pinport_exclude_from_pool");
  const allowlistErrors = messages("pinport_client_allowlist");
  const allowlistHelpId = "ext-settings-allowlist-help";

  return (
    <section className="ext-settings-page">
      <header className="module-header">
        <div>
          <h2>{t("扩展设置")}</h2>
          <p className="module-description">{t("管理连接导出、固定端口和 IP 质量检测的全局设置。")}</p>
        </div>
      </header>
      <ToastContainer toasts={toasts} onDismiss={dismissToast} />
      {configQuery.isPending && <p className="muted" role="status">{t("正在加载扩展设置…")}</p>}
      {configQuery.isError && (
        <div className="callout callout-error ext-settings-load-error">
          <p role="alert">{t("无法加载扩展设置。")}</p>
          <Button variant="secondary" size="sm" onClick={() => void configQuery.refetch()} disabled={configQuery.isFetching}>
            {t("重试")}
          </Button>
        </div>
      )}
      {values && (
        <form className="ext-settings-form" onSubmit={submit} onReset={reset} noValidate>
          {formErrors.length > 0 && (
            <div className="callout callout-error" role="alert">
              {formErrors.map((message) => <p key={message}>{message}</p>)}
            </div>
          )}
          <fieldset disabled={save.isPending} className="ext-settings-fields">
            <Card className="platform-list-card">
              <h3>{t("导出")}</h3>
              <div className="form-grid single-column">
                {textField("public_host", t("公开主机名或 IP"), {
                  help: t("用于固定端口连接信息的导出。请填写不带端口的主机名或 IP 地址。"),
                })}
              </div>
            </Card>
            <Card className="platform-list-card">
              <h3>{t("固定端口")}</h3>
              <div className="form-grid">
                {textField("pinport_port_start", t("起始端口"), { numeric: true })}
                {textField("pinport_port_end", t("结束端口"), { numeric: true })}
                {textField("pinport_egress_probe_interval", t("出口探测间隔"), {
                  help: t("每个端口所用节点的出口探测间隔，可填 10s 至 24h。"),
                })}
                <div className="field-group">
                  <span className="field-label" id="ext-settings-exclude-label">{t("从公共池排除已绑定的 IP")}</span>
                  <Switch
                    role="switch"
                    aria-labelledby="ext-settings-exclude-label"
                    checked={values.pinport_exclude_from_pool}
                    onChange={(event) => {
                      const checked = event.target.checked;
                      update("pinport_exclude_from_pool", (current) => ({ ...current, pinport_exclude_from_pool: checked }));
                    }}
                    {...errorAttributes("pinport_exclude_from_pool", poolErrors)}
                  />
                  <FieldMessages field="pinport_exclude_from_pool" errors={poolErrors} />
                </div>
                <div className="field-group field-span-2">
                  <label className="field-label" htmlFor="ext-settings-allowlist">{t("客户端白名单")}</label>
                  <Textarea
                    id="ext-settings-allowlist"
                    rows={4}
                    spellCheck={false}
                    value={values.pinport_client_allowlist}
                    onChange={(event) => {
                      const value = event.target.value;
                      update("pinport_client_allowlist", (current) => ({ ...current, pinport_client_allowlist: value }));
                    }}
                    invalid={allowlistErrors.length > 0}
                    {...errorAttributes("pinport_client_allowlist", allowlistErrors, allowlistHelpId)}
                  />
                  <p className="muted ext-settings-help" id={allowlistHelpId}>
                    {t("每行填写一个 IP 地址或 CIDR 网段。留空则不限制来源 IP。")}
                  </p>
                  <FieldMessages field="pinport_client_allowlist" errors={allowlistErrors} />
                </div>
              </div>
            </Card>
            <Card className="platform-list-card">
              <h3>{t("IP 质量")}</h3>
              <div className="form-grid">
                {textField("ipquality_workers", t("并发工作数"), { numeric: true })}
                {textField("ipquality_reconcile_interval", t("对账间隔"))}
              </div>
              <h4 id="ext-settings-source-heading">{t("数据源")}</h4>
              <div className="data-table-wrap ext-settings-table-wrap" role="region" aria-labelledby="ext-settings-source-heading" tabIndex={0}>
                <table className="data-table ext-settings-table" aria-labelledby="ext-settings-source-heading">
                  <thead>
                    <tr>
                      <th scope="col">{t("来源")}</th>
                      <th scope="col">{t("启用")}</th>
                      <th scope="col">{t("最小间隔")}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {SOURCE_NAMES.map((name) => {
                      const source = values.ipquality_sources[name];
                      const label = t(SOURCE_LABELS[name]);
                      const enabledField = `ipquality_sources.${name}.enabled` as const;
                      const intervalField = `ipquality_sources.${name}.min_interval` as const;
                      const enabledErrors = messages(enabledField);
                      const intervalErrors = messages(intervalField);
                      return (
                        <tr key={name}>
                          <th scope="row">{label}</th>
                          <td>
                            <Switch
                              role="switch"
                              aria-label={t("启用 {{source}}", { source: label })}
                              checked={source.enabled}
                              onChange={(event) => updateSource(name, "enabled", event.target.checked)}
                              {...errorAttributes(enabledField, enabledErrors)}
                            />
                            <FieldMessages field={enabledField} errors={enabledErrors} />
                          </td>
                          <td>
                            <Input
                              aria-label={t("{{source}} 的最小间隔", { source: label })}
                              value={source.min_interval}
                              onChange={(event) => updateSource(name, "min_interval", event.target.value)}
                              invalid={intervalErrors.length > 0}
                              spellCheck={false}
                              {...errorAttributes(intervalField, intervalErrors)}
                            />
                            <FieldMessages field={intervalField} errors={intervalErrors} />
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            </Card>
            <div className="detail-actions ext-settings-actions">
              <Button type="reset" variant="secondary" disabled={!draft && !errors.length}>{t("重置")}</Button>
              <Button type="submit">{save.isPending ? t("正在保存…") : t("保存")}</Button>
            </div>
          </fieldset>
        </form>
      )}
    </section>
  );
}
