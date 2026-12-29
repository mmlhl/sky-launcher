<!-- @summary 1:1 复刻国服 ConsoleShell 主壳层（切换非账号页自动隐藏账号列，设置弹出居中模态框） -->
<script setup lang="ts">
import { computed, onUnmounted, ref } from "vue";
import { LayoutGrid, Layers, Globe, Settings, Languages } from "lucide-vue-next";
import type { RunningInstance } from "../../../api/client";
import type { ShellState, WorkspaceTab } from "../../contract";
import { useI18n, type LocaleCode } from "../../../i18n";
import AppLogo from "../../../components/AppLogo.vue";
import ConsoleAccountList from "./ConsoleAccountList.vue";
import BatchBar from "../../../components/BatchBar.vue";
import ToastHost from "../../../components/ToastHost.vue";

const props = defineProps<{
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

const { locale, t, nextLocale, localeLabel } = useI18n();
const railWidth = ref(props.state.railWidth >= 220 ? props.state.railWidth : 264);
const dragging = ref(false);
let cleanupDivider: (() => void) | undefined;

function onDividerDown(e: MouseEvent) {
  cleanupDivider?.();
  e.preventDefault();
  dragging.value = true;
  const startX = e.clientX;
  const startW = railWidth.value;
  const move = (ev: MouseEvent) => {
    railWidth.value = Math.min(520, Math.max(220, startW + (ev.clientX - startX)));
  };
  const up = () => {
    dragging.value = false;
    window.removeEventListener("mousemove", move);
    window.removeEventListener("mouseup", up);
    window.removeEventListener("blur", up);
    cleanupDivider = undefined;
    emit("save-rail-width", railWidth.value);
  };
  window.addEventListener("mousemove", move);
  window.addEventListener("mouseup", up);
  window.addEventListener("blur", up);
  cleanupDivider = () => {
    window.removeEventListener("mousemove", move);
    window.removeEventListener("mouseup", up);
    window.removeEventListener("blur", up);
    dragging.value = false;
  };
}

function resizeRail(delta: number) {
  railWidth.value = Math.min(520, Math.max(220, railWidth.value + delta));
  emit("save-rail-width", railWidth.value);
}

function resetRail() {
  railWidth.value = 288;
  emit("save-rail-width", 288);
}

onUnmounted(() => cleanupDivider?.());

const allIds = computed(() => ["steam-current", ...props.state.accounts.map((a) => a.id)]);
const runningSet = computed(() => new Set(props.state.instances.map((i) => i.instance_id)));
const checkedRunningInstances = computed(() => {
  const checked = new Set(props.state.checkedIds);
  return props.state.instances.filter((i) => checked.has(i.instance_id));
});
const runningCheckedCount = computed(() => checkedRunningInstances.value.length);
const stoppableCheckedCount = computed(() =>
  props.canStopInstance
    ? checkedRunningInstances.value.filter((i) => props.canStopInstance!(i)).length
    : checkedRunningInstances.value.length
);
const deletableCount = computed(() => props.state.checkedIds.filter((id) => id !== "steam-current").length);

function selectAll() { emit("set-checked", allIds.value); }
function invertSelect() {
  const cur = new Set(props.state.checkedIds);
  emit("set-checked", allIds.value.filter((id) => !cur.has(id)));
}
function selectRunning() {
  emit("set-checked", allIds.value.filter((id) => runningSet.value.has(id)));
}
function toggleLocale() {
  emit("change-locale", nextLocale(locale.value));
}
</script>

<template>
  <div class="win">
    <div class="rail">
      <span class="rlogo" :title="t('app.name')"><AppLogo :size="22" variant="mark" /></span>
      <button
        class="rico"
        :class="{ on: state.activeTab === 'accounts' }"
        :title="t('nav.accounts')"
        @click="emit('select-tab', 'accounts')"
      >
        <LayoutGrid />
      </button>
      <button
        class="rico"
        :class="{ on: state.activeTab === 'groups' }"
        :title="t('nav.groups')"
        @click="emit('select-tab', 'groups')"
      >
        <Layers />
      </button>
      <button
        class="rico"
        :class="{ on: state.activeTab === 'tunnel' }"
        :title="t('nav.tunnel')"
        @click="emit('select-tab', 'tunnel')"
      >
        <Globe />
      </button>
      <button
        class="rico bottom"
        :title="localeLabel(nextLocale(locale))"
        @click="toggleLocale"
      >
        <Languages />
      </button>
      <button class="rico" :title="t('nav.settings')" @click="emit('open-settings')">
        <Settings />
      </button>
    </div>

    <!-- 仅在账号页显示账号列表列与分割线；切到其他 Tab 自动全宽释放空间 -->
    <template v-if="state.activeTab === 'accounts'">
      <ConsoleAccountList
        :state="state"
        :width="railWidth"
        @select-account="(id) => emit('select-account', id)"
        @toggle-check="(id) => emit('toggle-check', id)"
        @set-checked="(ids) => emit('set-checked', ids)"
        @open-add="emit('open-add')"
        @reorder-accounts="(ids) => emit('reorder-accounts', ids)"
        @toggle-mask="emit('toggle-mask')"
      />

      <div
        class="splitter"
        :class="{ dragging }"
        tabindex="0"
        role="separator"
        aria-orientation="vertical"
        @mousedown="onDividerDown"
        @dblclick="resetRail"
        @keydown.left.prevent="resizeRail(-12)"
        @keydown.right.prevent="resizeRail(12)"
      />

      <div class="det" :class="{ 'has-batch': state.checkedIds.length > 0 }"><slot /></div>
    </template>

    <div v-else class="full-pane"><slot /></div>

    <BatchBar
      v-if="state.activeTab === 'accounts'"
      :count="state.checkedIds.length"
      :running-checked-count="runningCheckedCount"
      :stoppable-checked-count="stoppableCheckedCount"
      :deletable-count="deletableCount"
      :busy="state.busy"
      @select-all="selectAll"
      @invert="invertSelect"
      @select-running="selectRunning"
      @clear="emit('set-checked', [])"
      @launch="emit('launch-batch')"
      @stop="emit('stop-batch')"
      @delete="emit('delete-batch')"
    />
    <ToastHost :lifted="state.activeTab === 'accounts' && state.checkedIds.length > 0" />
  </div>
</template>

<style scoped>
.det.has-batch {
  padding-bottom: 92px;
}

.rlogo .app-logo {
  width: 22px;
  height: 22px;
}
</style>
