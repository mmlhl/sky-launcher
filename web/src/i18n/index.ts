// @summary 前端响应式多语言注册表、系统语言探测与 Naive UI 语言包切换
import { computed, ref } from "vue";
import { dateEnUS, dateZhCN, enUS, zhCN } from "naive-ui";
import type { NDateLocale, NLocale } from "naive-ui";

/**
 * 语言代码（BCP 47，如 zh-CN / en-US / ja-JP）。
 * 新增语言只需两步：
 * 1. 在 ./locales/ 下新增 <code>.json（键集必须与 zh-CN.json 完全对齐，门禁会校验）；
 * 2. 在下方 localeRegistry 中追加一条元数据（原生语言名 + Naive UI 语言包）。
 */
export type LocaleCode = string;

interface LocaleMeta {
  /** 语言代码，须与 locales/<code>.json 文件名一致 */
  code: LocaleCode;
  /** 以该语言自身书写的名称，用于语言选择界面 */
  label: string;
  naive: NLocale;
  naiveDate: NDateLocale;
}

/** 回退语言：缺词条时依次回退到英文、再回退到基准语言（简体中文）。 */
export const FALLBACK_LOCALE: LocaleCode = "en-US";
const BASE_LOCALE: LocaleCode = "zh-CN";

const localeRegistry: LocaleMeta[] = [
  { code: "en-US", label: "English", naive: enUS, naiveDate: dateEnUS },
  { code: "zh-CN", label: "简体中文", naive: zhCN, naiveDate: dateZhCN },
];

const STORAGE_KEY = "sky_launcher_locale";

const catalogFiles = import.meta.glob<Record<string, unknown>>("./locales/*.json", {
  eager: true,
  import: "default",
});
const catalogs: Record<LocaleCode, Record<string, unknown>> = {};
for (const [file, messages] of Object.entries(catalogFiles)) {
  const code = file.replace(/^.*\//, "").replace(/\.json$/, "");
  catalogs[code] = messages;
}

/** 仅暴露同时具备词条文件与注册元数据的语言，避免出现选了却无翻译的情况。 */
export const supportedLocales: Array<{ label: string; value: LocaleCode }> = localeRegistry
  .filter((m) => catalogs[m.code])
  .map((m) => ({ label: m.label, value: m.code }));

function findMeta(code: LocaleCode): LocaleMeta | undefined {
  return localeRegistry.find((m) => m.code === code && catalogs[m.code]);
}

/** 判断给定值是否为当前已支持的语言代码。 */
export function isSupportedLocale(code: unknown): code is LocaleCode {
  return typeof code === "string" && Boolean(findMeta(code));
}

/** 将任意语言标签（如 en-GB、zh-Hans-CN、ja）匹配到受支持语言；无法匹配时返回 undefined。 */
export function matchLocale(tag: string | undefined | null): LocaleCode | undefined {
  const low = String(tag || "").trim().toLowerCase();
  if (!low) return undefined;
  const exact = supportedLocales.find((l) => l.value.toLowerCase() === low);
  if (exact) return exact.value;
  const primary = low.split(/[-_]/)[0];
  const sameLang = supportedLocales.find((l) => l.value.toLowerCase().split("-")[0] === primary);
  return sameLang?.value;
}

function detectInitialLocale(): LocaleCode {
  try {
    const saved = localStorage.getItem(STORAGE_KEY);
    if (isSupportedLocale(saved)) return saved;
  } catch {
    // 忽略无 localStorage 环境
  }
  const prefs =
    typeof navigator !== "undefined"
      ? [...(navigator.languages || []), navigator.language].filter(Boolean)
      : [];
  for (const tag of prefs) {
    const hit = matchLocale(tag);
    if (hit) return hit;
  }
  return isSupportedLocale(FALLBACK_LOCALE) ? FALLBACK_LOCALE : supportedLocales[0]?.value ?? BASE_LOCALE;
}

const currentLocale = ref<LocaleCode>(detectInitialLocale());

function lookup(obj: Record<string, unknown> | undefined, key: string): string | undefined {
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
  if (!isSupportedLocale(loc)) return;
  currentLocale.value = loc;
  try {
    localStorage.setItem(STORAGE_KEY, loc);
  } catch {
    // 忽略持久化异常
  }
}

/** 返回语言列表中当前语言的下一个语言（用于侧栏快捷循环切换）。 */
export function nextLocale(loc: LocaleCode = currentLocale.value): LocaleCode {
  const list = supportedLocales.map((l) => l.value);
  if (list.length === 0) return loc;
  const idx = list.indexOf(loc);
  return list[(idx + 1) % list.length];
}

/** 返回语言代码对应的原生显示名。 */
export function localeLabel(loc: LocaleCode): string {
  return findMeta(loc)?.label ?? loc;
}

export function t(key: string, params?: Record<string, string | number>): string {
  let msg =
    lookup(catalogs[currentLocale.value], key) ??
    lookup(catalogs[FALLBACK_LOCALE], key) ??
    lookup(catalogs[BASE_LOCALE], key) ??
    key;
  if (params) {
    for (const [k, v] of Object.entries(params)) {
      msg = msg.replaceAll(`{${k}}`, String(v));
    }
  }
  return msg;
}

export function useI18n() {
  const naiveLocale = computed(() => (findMeta(currentLocale.value) ?? localeRegistry[0]).naive);
  const naiveDateLocale = computed(() => (findMeta(currentLocale.value) ?? localeRegistry[0]).naiveDate);
  return { locale: currentLocale, setLocale, t, naiveLocale, naiveDateLocale, supportedLocales, nextLocale, localeLabel };
}
