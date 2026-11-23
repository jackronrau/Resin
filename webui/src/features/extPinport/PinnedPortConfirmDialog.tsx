import { useEffect, useRef } from "react";
import { Button } from "../../components/ui/Button";
import { usePinportI18n } from "./i18n/usePinportI18n";

type Props = {
  title: string;
  message: string;
  error: string;
  pending: boolean;
  confirmLabel: string;
  destructive?: boolean;
  onCancel: () => void;
  onConfirm: () => void;
};

export function PinnedPortConfirmDialog({
  title, message, error, pending, confirmLabel, destructive, onCancel, onConfirm,
}: Props) {
  const t = usePinportI18n();
  const dialogRef = useRef<HTMLDialogElement>(null);

  useEffect(() => {
    const dialog = dialogRef.current;
    dialog?.showModal();
    return () => dialog?.close();
  }, []);

  return (
    <dialog
      ref={dialogRef}
      className="card modal-card pinned-ports-dialog"
      aria-labelledby="pinned-port-confirm-title"
      aria-describedby="pinned-port-confirm-message"
      onCancel={(event) => {
        event.preventDefault();
        if (!pending) onCancel();
      }}
    >
      <div className="modal-header">
        <h3 id="pinned-port-confirm-title">{title}</h3>
      </div>
      <p id="pinned-port-confirm-message">{message}</p>
      {error && <p className="callout callout-error" role="alert">{error}</p>}
      <div className="pinned-ports-actions">
        <Button variant="secondary" disabled={pending} onClick={onCancel}>{t("取消")}</Button>
        <Button variant={destructive ? "danger" : "primary"} disabled={pending} onClick={onConfirm}>
          {confirmLabel}
        </Button>
      </div>
    </dialog>
  );
}
