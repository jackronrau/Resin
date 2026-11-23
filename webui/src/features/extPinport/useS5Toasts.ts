import { useCallback, useRef, useState } from "react";

export type S5Toast = {
  tone: "success" | "error";
  text: string;
  link?: { to: string; label: string };
};

export type S5ToastItem = S5Toast & { id: number };

export function useS5Toasts() {
  const [toasts, setToasts] = useState<S5ToastItem[]>([]);
  const nextId = useRef(0);

  const showToast = useCallback((toast: S5Toast) => {
    const id = nextId.current++;
    setToasts((current) => [...current, { ...toast, id }]);
  }, []);

  const dismissToast = useCallback((id: number) => {
    setToasts((current) => current.filter((toast) => toast.id !== id));
  }, []);

  return { toasts, showToast, dismissToast };
}
