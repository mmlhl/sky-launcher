// @summary 非阻塞右下角 Toast 通知状态管理
import { ref } from "vue";

export interface ToastItem {
  id: number;
  kind: "success" | "error" | "info";
  text: string;
}

const toasts = ref<ToastItem[]>([]);
let nextId = 1;

export function useToast() {
  function push(kind: ToastItem["kind"], text: string, ttlMs = 3200) {
    if (!text) return;
    const id = nextId++;
    toasts.value = [...toasts.value.slice(-3), { id, kind, text }];
    window.setTimeout(() => dismiss(id), ttlMs);
  }

  function dismiss(id: number) {
    toasts.value = toasts.value.filter((t) => t.id !== id);
  }

  return {
    toasts,
    success: (text: string) => push("success", text),
    error: (text: string) => push("error", text, 4800),
    info: (text: string) => push("info", text),
    dismiss
  };
}
