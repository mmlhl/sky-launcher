// @summary 皮肤壳层注册表与扩展入口（后续新增样式仅需在此追加一项）
import type { ShellId, ShellMeta } from "./contract";
import { consoleThemeOverrides } from "./theme";
import ConsoleShell from "./skins/console/ConsoleShell.vue";

// EXTEND-GUIDE（新增 UI 风格步骤）：
// 1. 在 contract.ts 的 ShellId 联合类型追加新 ID，并在 skins/<name>/ 新建壳组件；
// 2. 在下方 shellRegistry 注册该风格与主题 Token（删除时移除对应目录与注册项即可）。
export const DEFAULT_SHELL_ID: ShellId = "console";

export const shellRegistry: Record<ShellId, ShellMeta> = {
  console: {
    id: "console",
    labelKey: "shell.console",
    themeOverrides: consoleThemeOverrides,
    component: ConsoleShell,
  },
};

export function resolveShell(id?: string): ShellMeta {
  if (id && id in shellRegistry) {
    return shellRegistry[id as ShellId];
  }
  return shellRegistry[DEFAULT_SHELL_ID];
}
