<!-- @summary 皮肤宿主容器：按注册表动态挂载当前风格壳层 -->
<script setup lang="ts">
import { computed } from "vue";
import { NConfigProvider, darkTheme } from "naive-ui";
import { resolveShell } from "./registry";
import type { RunningInstance } from "../api/client";
import type { ShellId, ShellState, WorkspaceTab } from "./contract";
import { useI18n, type LocaleCode } from "../i18n";

const props = defineProps<{
  shellId?: ShellId;
  state: ShellState;
  canStopInstance?: (inst: RunningInstance) => boolean;
}>();

const emit = defineEmits<{
  (e: "select-tab", tab: WorkspaceTab): void;
  (e: "select-account", id: string): void;
  (e: "toggle-check", id: string): void;
  (e: "set-checked", ids: string[]): void;
  (e: "open-add"): void;
  (e: "open-settings"): void;
  (e: "launch-batch"): void;
  (e: "stop-batch"): void;
  (e: "delete-batch"): void;
  (e: "reorder-accounts", ids: string[]): void;
  (e: "toggle-mask"): void;
  (e: "save-rail-width", width: number): void;
  (e: "change-locale", locale: LocaleCode): void;
}>();

const { naiveLocale, naiveDateLocale } = useI18n();
const entry = computed(() => resolveShell(props.shellId));
</script>

<template>
  <n-config-provider
    :theme="darkTheme"
    :theme-overrides="entry.themeOverrides"
    :locale="naiveLocale"
    :date-locale="naiveDateLocale"
    style="height: 100%"
  >
    <component
      :is="entry.component"
      :state="state"
      :can-stop-instance="canStopInstance"
      @select-tab="(v: WorkspaceTab) => emit('select-tab', v)"
      @select-account="(v: string) => emit('select-account', v)"
      @toggle-check="(v: string) => emit('toggle-check', v)"
      @set-checked="(v: string[]) => emit('set-checked', v)"
      @open-add="emit('open-add')"
      @open-settings="emit('open-settings')"
      @launch-batch="emit('launch-batch')"
      @stop-batch="emit('stop-batch')"
      @delete-batch="emit('delete-batch')"
      @reorder-accounts="(v: string[]) => emit('reorder-accounts', v)"
      @toggle-mask="emit('toggle-mask')"
      @save-rail-width="(w: number) => emit('save-rail-width', w)"
      @change-locale="(v: LocaleCode) => emit('change-locale', v)"
    >
      <slot />
    </component>
  </n-config-provider>
</template>
