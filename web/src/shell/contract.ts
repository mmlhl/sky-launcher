// @summary 皮肤壳层统一契约：隔离左侧图标导轨/账号列与右侧工作区
import type { Component } from "vue";
import type { GlobalThemeOverrides } from "naive-ui";
import type { Account, AppConfig, RunningInstance, TunnelStatus } from "../api/client";

export type ShellId = "console";
export type WorkspaceTab = "accounts" | "groups" | "tunnel";

export interface ShellState {
  activeTab: WorkspaceTab;
  selectedAccountId: string;
  checkedIds: string[];
  accounts: Account[];
  instances: RunningInstance[];
  config: AppConfig | null;
  tunnel: TunnelStatus | null;
  health: string;
  busy: boolean;
  maskEnabled: boolean;
  railWidth: number;
}

export interface ShellMeta {
  id: ShellId;
  labelKey: string;
  themeOverrides: GlobalThemeOverrides;
  component: Component;
}
