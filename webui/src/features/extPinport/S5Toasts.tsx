import { useEffect } from "react";
import { createPortal } from "react-dom";
import { Link } from "react-router-dom";
import { X } from "lucide-react";
import { usePinportI18n } from "./i18n/usePinportI18n";
import type { S5ToastItem } from "./useS5Toasts";
import "./s5.css";

type Props = {
  toasts: readonly S5ToastItem[];
  onDismiss: (id: number) => void;
};

function Toast({ toast, onDismiss }: { toast: S5ToastItem; onDismiss: Props["onDismiss"] }) {
  const t = usePinportI18n();
  const { id, tone, text, link } = toast;

  useEffect(() => {
    const timeout = setTimeout(() => onDismiss(id), tone === "success" ? 3_000 : 5_000);
    return () => clearTimeout(timeout);
  }, [id, onDismiss, tone]);

  return (
    <div className={`toast-item toast-${tone}`}>
      <span className="toast-text">
        {text}
        {link && <> <Link className="s5-toast-link" to={link.to}>{link.label}</Link></>}
      </span>
      <button type="button" className="toast-close" aria-label={t("关闭")} onClick={() => onDismiss(id)}>
        <X size={14} aria-hidden="true" />
      </button>
    </div>
  );
}

export function S5Toasts({ toasts, onDismiss }: Props) {
  if (toasts.length === 0) return null;

  const content = (
    <div className="toast-container" aria-live="polite">
      {toasts.map((toast) => <Toast key={toast.id} toast={toast} onDismiss={onDismiss} />)}
    </div>
  );
  return typeof document === "undefined" ? content : createPortal(content, document.body);
}
