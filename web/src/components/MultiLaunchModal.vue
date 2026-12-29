<!-- @summary 多开启动选项毛玻璃弹层（排列模式分段选择、实时缩略图预览与画质/小窗参数覆盖） -->
<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { AlertTriangle, Layers, LayoutGrid, Maximize2, PanelLeft, Play, X } from "lucide-vue-next";
import { apiPost, type AppConfig, type LaunchOptions, type LayoutPlanResult } from "../api/client";
import { useI18n } from "../i18n";
import LayoutMiniThumb from "./LayoutMiniThumb.vue";

const props = defineProps<{
  show: boolean;
  count: number;
  accountLabels: string[];
  duplicateSteamLabels?: string[];
  config: AppConfig | null;
  busy: boolean;
}>();

const effectiveCount = computed(() =>
  Math.max(0, props.count - (props.duplicateSteamLabels?.length || 0))
);

const emit = defineEmits<{
  (e: "close"): void;
  (e: "confirm", opts: Omit<LaunchOptions, "ids" | "skip_failed">): void;
}>();

const { t } = useI18n();

const layoutMode = ref("tile");
const smallWindow = ref(false);
const displayMode = ref("");
const qualityMode = ref("");
const qualityFps = ref(0);
const autoEnterMode = ref<"" | "on" | "off">("");
const plan = ref<LayoutPlanResult | null>(null);
let planReqId = 0;

function normalizeLayoutMode(mode?: string): "tile" | "focus" | "cascade" | "fullscreen" {
  const m = (mode || "").trim().toLowerCase();
  if (m === "fullscreen") return "fullscreen";
  if (m === "focus" || m === "master" || m === "auto" || m === "lshape") return "focus";
  if (m === "cascade" || m.startsWith("cascade:")) return "cascade";
  return "tile";
}

watch(
  () => props.show,
  (open) => {
    if (!open) return;
    layoutMode.value = normalizeLayoutMode(props.config?.default_layout_mode);
    smallWindow.value = Boolean(props.config?.small_window);
    displayMode.value = "";
    qualityMode.value = "";
    qualityFps.value = 0;
    autoEnterMode.value = "";
  },
  { immediate: true }
);

watch(
  () => [props.show, layoutMode.value, smallWindow.value, effectiveCount.value] as const,
  async ([open, mode, smallWin, cnt]) => {
    if (!open || cnt <= 0) {
      plan.value = null;
      return;
    }
    const reqId = ++planReqId;
    try {
      const res = await apiPost<LayoutPlanResult>("/api/layout/plan", {
        mode,
        count: cnt,
        small_window: smallWin
      });
      if (reqId === planReqId) {
        plan.value = res;
      }
    } catch {
      if (reqId === planReqId) {
        plan.value = null;
      }
    }
  },
  { immediate: true }
);

function onConfirm() {
  const isFullscreen = layoutMode.value === "fullscreen";
  const opts: Omit<LaunchOptions, "ids" | "skip_failed"> = {
    layout_mode: layoutMode.value,
    small_window: isFullscreen ? false : smallWindow.value
  };
  if (isFullscreen) {
    opts.display_mode = "fullscreen";
  } else if (displayMode.value) {
    opts.display_mode = displayMode.value;
  }
  if (qualityMode.value) opts.quality_mode = qualityMode.value;
  if (qualityFps.value > 0) opts.quality_fps = qualityFps.value;
  if (autoEnterMode.value === "on") opts.auto_enter = true;
  else if (autoEnterMode.value === "off") opts.auto_enter = false;
  emit("confirm", opts);
}

function onEsc(e: KeyboardEvent) {
  if (props.show && e.key === "Escape") emit("close");
}

onMounted(() => window.addEventListener("keydown", onEsc));
onUnmounted(() => window.removeEventListener("keydown", onEsc));
</script>

<template>
  <div v-if="show" class="mask" @click.self="emit('close')">
    <div class="modal compact multi-modal" role="dialog" aria-modal="true">
      <header class="mhead">
        <div class="mhead-title">
          <b>{{ t("multiLaunch.title") }}</b>
          <span class="mhead-sub">{{ t("multiLaunch.subtitle", { n: effectiveCount }) }}</span>
        </div>
        <button type="button" class="mclose" @click="emit('close')"><X :size="16" /></button>
      </header>

      <div class="content-pane multi-body">
        <div v-if="accountLabels.length" class="acct-chips">
          <span v-for="(lbl, idx) in accountLabels.slice(0, 5)" :key="idx" class="acct-chip">{{ lbl }}</span>
          <span v-if="accountLabels.length > 5" class="acct-chip more">+{{ accountLabels.length - 5 }}</span>
        </div>

        <div v-if="duplicateSteamLabels && duplicateSteamLabels.length > 0" class="plan-hint">
          <AlertTriangle :size="14" class="plan-hint-ico" />
          <span class="plan-hint-text">{{ t("multiLaunch.sameSteamWarn", { names: duplicateSteamLabels.join("、") }) }}</span>
        </div>

        <div class="block">
          <div class="block-head">
            <span class="block-label">{{ t("multiLaunch.layoutLabel") }}</span>
          </div>
          <div class="segs segs-full">
            <button type="button" :class="{ on: layoutMode === 'tile' }" @click="layoutMode = 'tile'">
              <LayoutGrid :size="13" /><span>{{ t("layoutModes.tile") }}</span>
            </button>
            <button type="button" :class="{ on: layoutMode === 'focus' }" @click="layoutMode = 'focus'">
              <PanelLeft :size="13" /><span>{{ t("layoutModes.focus") }}</span>
            </button>
            <button type="button" :class="{ on: layoutMode === 'cascade' }" @click="layoutMode = 'cascade'">
              <Layers :size="13" /><span>{{ t("layoutModes.cascade") }}</span>
            </button>
            <button type="button" :class="{ on: layoutMode === 'fullscreen' }" @click="layoutMode = 'fullscreen'">
              <Maximize2 :size="13" /><span>{{ t("layoutModes.fullscreen") }}</span>
            </button>
          </div>
        </div>

        <div class="card">
          <div class="srow compact-row" :class="{ 'row-disabled': layoutMode === 'fullscreen' }">
            <div class="srow-meta">
              <div class="srow-title">{{ t("multiLaunch.smallWindow") }}</div>
            </div>
            <input v-model="smallWindow" type="checkbox" class="switch" :disabled="layoutMode === 'fullscreen'" />
          </div>
        </div>

        <div class="block">
          <div class="block-head">
            <span class="block-label">{{ t("multiLaunch.previewLabel") }}</span>
            <span v-if="plan?.work_area" class="mono dim-text">
              <template v-if="plan.window_w && plan.window_h && layoutMode !== 'fullscreen' && plan.mode !== 'fullscreen'">
                {{ plan.window_w }}×{{ plan.window_h }} ·
              </template>
              {{ plan.work_area.w }}×{{ plan.work_area.h }}
            </span>
          </div>
          <LayoutMiniThumb
            :work-area="plan?.work_area"
            :rects="plan?.rects || []"
            :fullscreen="layoutMode === 'fullscreen'"
            :count="effectiveCount"
          />
          <div v-if="plan && !plan.feasible && plan.reason" class="plan-hint">
            <AlertTriangle :size="13" class="plan-hint-ico" />
            <span class="plan-hint-text">{{ plan.reason }}</span>
            <button
              v-if="!smallWindow && (layoutMode === 'tile' || layoutMode === 'focus')"
              type="button"
              class="plan-hint-btn"
              @click="smallWindow = true"
            >
              {{ t("multiLaunch.enableSmallWindow") }}
            </button>
          </div>
        </div>

        <div class="opts-grid">
          <label class="field" :class="{ 'field-disabled': layoutMode === 'fullscreen' }">
            <span>{{ t("prefs.displayMode") }}</span>
            <select
              class="ctrl-sel"
              :disabled="layoutMode === 'fullscreen'"
              :value="layoutMode === 'fullscreen' ? 'fullscreen' : displayMode"
              @change="(e) => { displayMode = (e.target as HTMLSelectElement).value; }"
            >
              <option value="">{{ t("multiLaunch.followConfig") }}</option>
              <option value="window">{{ t("prefs.displayWindow") }}</option>
              <option value="fullscreen">{{ t("prefs.displayFullscreen") }}</option>
            </select>
          </label>
          <label class="field">
            <span>{{ t("prefs.qualityMode") }}</span>
            <select v-model="qualityMode" class="ctrl-sel">
              <option value="">{{ t("multiLaunch.followConfig") }}</option>
              <option value="LowPower">{{ t("prefs.qualityLowPower") }}</option>
              <option value="Default">{{ t("prefs.qualityDefault") }}</option>
              <option value="HighQuality">{{ t("prefs.qualityHigh") }}</option>
              <option value="Presentation">{{ t("prefs.qualityPresentation") }}</option>
            </select>
          </label>
          <label class="field">
            <span>{{ t("prefs.fpsLabel") }}</span>
            <select v-model="qualityFps" class="ctrl-sel">
              <option :value="0">{{ t("multiLaunch.followConfig") }}</option>
              <option :value="30">30 FPS</option>
              <option :value="60">60 FPS</option>
              <option :value="120">120 FPS</option>
            </select>
          </label>
          <label class="field">
            <span>{{ t("prefs.autoEnter") }}</span>
            <select v-model="autoEnterMode" class="ctrl-sel">
              <option value="">{{ t("multiLaunch.followConfig") }}</option>
              <option value="on">{{ t("prefs.autoEnterOn") }}</option>
              <option value="off">{{ t("prefs.autoEnterOff") }}</option>
            </select>
          </label>
        </div>
      </div>

      <footer class="mfoot">
        <button type="button" class="ctrl-btn" @click="emit('close')">{{ t("actions.cancel") }}</button>
        <button type="button" class="primary-btn" :disabled="busy || effectiveCount <= 0" @click="onConfirm">
          <Play :size="14" /><span>{{ t("multiLaunch.launchBtn", { n: effectiveCount }) }}</span>
        </button>
      </footer>
    </div>
  </div>
</template>

<style scoped>
.multi-modal {
  width: 500px;
  max-height: calc(100vh - 36px);
}

.multi-body {
  gap: 10px;
  padding: 14px 18px 16px;
}

.multi-body > * {
  flex-shrink: 0;
}

.acct-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.acct-chip {
  display: inline-flex;
  align-items: center;
  height: 22px;
  padding: 0 8px;
  border-radius: 6px;
  background: rgba(255, 255, 255, 0.045);
  border: 1px solid var(--line);
  font-size: 11.5px;
  color: var(--tx);
  max-width: 140px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.acct-chip.more {
  color: var(--dim);
}

.block {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.block-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.block-label {
  font-size: 12px;
  color: var(--dim);
}

.dim-text {
  color: var(--faint);
}

.plan-hint {
  display: flex;
  align-items: flex-start;
  gap: 7px;
  padding: 7px 10px;
  border-radius: 8px;
  border: 1px solid rgba(232, 180, 92, 0.24);
  background: rgba(232, 180, 92, 0.08);
  color: var(--warn, #f0c272);
  font-size: 11.5px;
  line-height: 1.45;
}

.plan-hint-ico {
  flex: none;
  margin-top: 2px;
}

.plan-hint-text {
  flex: 1;
  min-width: 0;
}

.plan-hint-btn {
  flex: none;
  padding: 2px 8px;
  border-radius: 6px;
  border: 1px solid rgba(232, 180, 92, 0.42);
  background: rgba(232, 180, 92, 0.14);
  color: #f6d496;
  font-family: inherit;
  font-size: 11px;
  font-weight: 500;
  white-space: nowrap;
  cursor: pointer;
  transition: background-color 0.15s ease-out, border-color 0.15s ease-out;
}

.plan-hint-btn:hover {
  background: rgba(232, 180, 92, 0.24);
  border-color: rgba(232, 180, 92, 0.68);
}

.segs-full {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  width: 100%;
}

.segs-full button {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 5px;
}

.compact-row {
  padding: 10px 14px;
}

.row-disabled {
  opacity: 0.48;
}

.row-disabled .switch,
.field-disabled .ctrl-sel {
  cursor: not-allowed;
}

.field-disabled {
  opacity: 0.65;
}

.opts-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 10px;
}

.field {
  display: flex;
  flex-direction: column;
  gap: 5px;
  font-size: 12px;
  color: var(--dim);
}
</style>
