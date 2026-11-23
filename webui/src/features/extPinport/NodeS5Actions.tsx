import { useState } from "react";
import { skipToken, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { Button } from "../../components/ui/Button";
import { Input } from "../../components/ui/Input";
import { pinportApi } from "./api";
import { CopyS5LinkButton } from "./CopyS5LinkButton";
import { usePinportI18n } from "./i18n/usePinportI18n";
import { findBindingsForIP, s5ButtonState } from "./s5Actions";
import type { S5Binding, S5ButtonState, S5Create, S5Hint, S5Lookup } from "./s5Actions";
import { S5Toasts } from "./S5Toasts";
import { useS5Toasts } from "./useS5Toasts";
import type { S5Toast } from "./useS5Toasts";
import type { PinportCreateBody } from "./types";
import "./s5.css";

type Props = {
  ip: string | null;
  hintPorts?: S5Hint;
};

type ViewProps = {
  ip: Props["ip"];
  state: S5ButtonState;
  label: string;
  onLabelChange: (value: string) => void;
  onCreate: (ip: string) => void;
  onRetry: () => void;
  showToast: (toast: S5Toast) => void;
};

export function NodeS5ActionsView({ ip, state, label, onLabelChange, onCreate, onRetry, showToast }: ViewProps) {
  const t = usePinportI18n();
  let content;

  switch (state.kind) {
    case "disabled":
      content = <p className="platform-op-hint">{t(state.reasonKey)}</p>;
      break;
    case "loading":
      content = (
        <div role="status">
          <p className="platform-op-hint">{t("正在查询 SOCKS5 固定端口…")}</p>
          {state.hintPorts.length > 0 && <span className="mono">{state.hintPorts.join(", ")}</span>}
        </div>
      );
      break;
    case "lookup_error":
      content = (
        <>
          <p className="callout callout-error" role="alert">{state.message}</p>
          <Button size="sm" variant="secondary" onClick={onRetry}>{t("重试")}</Button>
        </>
      );
      break;
    case "existing":
    case "created":
      content = (
        <>
          <span className="mono">{state.port}</span>
          <CopyS5LinkButton key={state.id} id={state.id} showToast={showToast} />
          <Link to={`/pinned-ports?port=${state.port}`}>{t("查看端口")}</Link>
        </>
      );
      break;
    case "create":
      content = (
        <>
          {state.error && <p className="callout callout-error" role="alert">{state.error}</p>}
          <Input
            value={label}
            onChange={(event) => onLabelChange(event.target.value)}
            aria-label={t("备注（可选）")}
            placeholder={t("备注（可选）")}
          />
          <Button size="sm" disabled={!ip} onClick={() => { if (ip) onCreate(ip); }}>
            {t("设为 S5 端口")}
          </Button>
        </>
      );
      break;
    case "creating":
      content = <p className="platform-op-hint" role="status">{t("正在创建…")}</p>;
      break;
  }

  return (
    <section className="platform-op-item s5-actions">
      <div className="platform-op-copy"><h5>{t("SOCKS5 固定端口")}</h5></div>
      <div className="s5-controls">{content}</div>
    </section>
  );
}

const LIST_KEY = ["ext-pinned-ports", "list"] as const;
function bindingsKey(ip: string | null) {
  return [...LIST_KEY, "by-ip", ip] as const;
}

function NodeS5ActionsForIP({ ip, hintPorts }: Props) {
  const t = usePinportI18n();
  const queryClient = useQueryClient();
  const [label, setLabel] = useState("");
  const { toasts, showToast, dismissToast } = useS5Toasts();
  const query = useQuery({
    queryKey: bindingsKey(ip),
    queryFn: ip && !ip.includes(":") ? () => findBindingsForIP(ip) : skipToken,
  });
  const mutation = useMutation({
    mutationFn: (body: PinportCreateBody) => pinportApi.create(body),
    onSuccess: ({ id, port }, { ip: submittedIP }) => {
      queryClient.setQueryData<S5Binding[]>(
        bindingsKey(submittedIP),
        (bindings = []) => [...bindings.filter((binding) => binding.id !== id), { id, port }],
      );
      void queryClient.invalidateQueries({ queryKey: LIST_KEY });
      void queryClient.invalidateQueries({ queryKey: ["nodes"] });
      void queryClient.invalidateQueries({ queryKey: ["node"] });
    },
  });

  let lookup: S5Lookup = { status: "loading" };
  if (query.isSuccess) {
    lookup = { status: "success", bindings: query.data };
  } else if (query.isError && !query.isFetching) {
    lookup = { status: "error", message: query.error.message || t("未知错误") };
  }

  let create: S5Create = { status: "idle" };
  switch (mutation.status) {
    case "pending":
      create = { status: "pending", ip: mutation.variables.ip };
      break;
    case "success":
      // Keep the refreshed lookup authoritative if the binding has since moved or been deleted.
      if (query.data?.some(({ id }) => id === mutation.data.id)) {
        create = { status: "success", ip: mutation.variables.ip, binding: mutation.data };
      }
      break;
    case "error":
      if (mutation.variables) {
        create = { status: "error", ip: mutation.variables.ip, message: mutation.error.message || t("未知错误") };
      }
      break;
  }

  return (
    <>
      <NodeS5ActionsView
        ip={ip}
        state={s5ButtonState({ ip, hint: hintPorts, lookup, create })}
        label={label}
        onLabelChange={setLabel}
        onCreate={(submittedIP) => mutation.mutate({ ip: submittedIP, label: label.trim() })}
        onRetry={() => void query.refetch()}
        showToast={showToast}
      />
      <S5Toasts toasts={toasts} onDismiss={dismissToast} />
    </>
  );
}

export function NodeS5Actions(props: Props) {
  return <NodeS5ActionsForIP key={props.ip} {...props} />;
}
