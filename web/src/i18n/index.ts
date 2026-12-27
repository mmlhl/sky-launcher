// @summary 前端响应式多语言与 Naive UI 语言包切换
import { computed, ref } from "vue";
import { dateEnUS, dateZhCN, enUS, zhCN } from "naive-ui";
import zhMessages from "./locales/zh-CN.json";
import enMessages from "./locales/en-US.json";

export type LocaleCode = "zh-CN" | "en-US";

const STORAGE_KEY = "sky_launcher_locale";
const catalogs: Record<LocaleCode, Record<string, unknown>> = {
  "zh-CN": zhMessages,
  "en-US": enMessages,
};

export const supportedLocales: Array<{ label: string; value: LocaleCode }> = [
  { label: "简体中文", value: "zh-CN" },
  { label: "English", value: "en-US" },
];

function detectInitialLocale(): LocaleCode {
  try {
    const saved = localStorage.getItem(STORAGE_KEY);
    if (saved === "zh-CN" || saved === "en-US") return saved;
  } catch {
    // 忽略无 localStorage 环境
  }
  const nav = (typeof navigator !== "undefined" ? navigator.language : "zh-CN").toLowerCase();
  return nav.startsWith("en") ? "en-US" : "zh-CN";
}

const currentLocale = ref<LocaleCode>(detectInitialLocale());

function lookup(obj: Record<string, unknown>, key: string): string | undefined {
  let cur: unknown = obj;
  for (const part of key.split(".")) {
    if (!cur || typeof cur !== "object") return undefined;
    cur = (cur as Record<string, unknown>)[part];
  }
  return typeof cur === "string" ? cur : undefined;
}

export function getLocale(): LocaleCode {
  return currentLocale.value;
}

export function setLocale(loc: LocaleCode): void {
  currentLocale.value = loc;
  try {
    localStorage.setItem(STORAGE_KEY, loc);
  } catch {
    // 忽略持久化异常
  }
}

export function t(key: string, params?: Record<string, string | number>): string {
  let msg = lookup(catalogs[currentLocale.value], key) ?? lookup(catalogs["zh-CN"], key) ?? key;
  if (params) {
    for (const [k, v] of Object.entries(params)) {
      msg = msg.replaceAll(`{${k}}`, String(v));
    }
  }
  return msg;
}

export function useI18n() {
  const naiveLocale = computed(() => (currentLocale.value === "en-US" ? enUS : zhCN));
  const naiveDateLocale = computed(() => (currentLocale.value === "en-US" ? dateEnUS : dateZhCN));
  return { locale: currentLocale, setLocale, t, naiveLocale, naiveDateLocale, supportedLocales };
}
