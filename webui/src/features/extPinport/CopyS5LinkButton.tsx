import { useState } from "react";
import { Button } from "../../components/ui/Button";
import { exportPinnedPorts } from "./exportClient";
import { usePinportI18n } from "./i18n/usePinportI18n";
import { copyS5Link } from "./s5Link";
import type { S5Toast } from "./useS5Toasts";
import "./s5.css";

type Props = {
  id: string;
  showToast: (toast: S5Toast) => void;
};

function selectLink(input: HTMLInputElement | null) {
  if (input) {
    input.focus();
    input.select();
  }
}

export function CopyS5LinkButton({ id, showToast }: Props) {
  const t = usePinportI18n();
  const [copying, setCopying] = useState(false);
  const [fallback, setFallback] = useState<{ id: string; link: string }>();

  async function copy() {
    setCopying(true);
    setFallback(undefined);
    const result = await copyS5Link(id, {
      exportFn: exportPinnedPorts,
      clipboard: globalThis.navigator?.clipboard,
    });
    setCopying(false);
    switch (result.kind) {
      case "copied":
        showToast({ tone: "success", text: t("已复制 SOCKS5 链接") });
        break;
      case "needs_public_host":
        showToast({
          tone: "error",
          text: t("导出前请先配置公网主机"),
          link: { to: "/ext-settings", label: t("前往扩展设置") },
        });
        break;
      case "fallback":
        setFallback({ id, link: result.link });
        break;
      case "error":
        showToast({ tone: "error", text: t(result.message) });
        break;
    }
  }

  return (
    <div className="s5-copy">
      <Button size="sm" variant="secondary" onClick={() => void copy()} disabled={copying}>
        {t("复制 SOCKS5 链接")}
      </Button>
      {fallback?.id === id && (
        <input
          ref={selectLink}
          className="input mono"
          value={fallback.link}
          aria-label={t("SOCKS5 链接")}
          readOnly
        />
      )}
    </div>
  );
}
