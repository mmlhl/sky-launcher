<!-- @summary 交互式多屏容器画布（按比例渲染物理显示器、拖拽移动/缩放容器框并实时预览内部预设槽位） -->
<script setup lang="ts">
import { computed, onUnmounted, ref } from "vue";
import { RefreshCw, Star } from "lucide-vue-next";
import type { DockContainer, MonitorInfo } from "../api/client";
import { useI18n } from "../i18n";
import { DOCK_CHROME, DEFAULT_TARGET, solvePreset } from "../dock/presetMath";
import { computeSavedLayoutPreviewRects, shouldRestoreSavedLayout } from "../dock/savedLayout";

const props = defineProps<{
  monitors: MonitorInfo[];
  docks: DockContainer[];
  activeDockIdx: number;
  labelForAccount: (id: string) => string;
}>();

const emit = defineEmits<{
  (e: "select-dock", idx: number): void;
  (e: "update-dock-rect", idx: number, rect: { x: number; y: number; w: number; h: number }): void;
  (e: "refresh-monitors"): void;
}>();

const { t } = useI18n();
const canvasRef = ref<HTMLElement | null>(null);

const safeMonitors = computed<MonitorInfo[]>(() =>
  props.monitors.length
    ? props.monitors
    : [{ index: 0, primary: true, work_area: { x: 0, y: 0, w: 1920, h: 1040 }, bounds: { x: 0, y: 0, w: 1920, h: 1080 } }]
);

const canvasBounds = computed(() => {
  let minX = Infinity;
  let minY = Infinity;
  let maxX = -Infinity;
  let maxY = -Infinity;
  for (const m of safeMonitors.value) {
    minX = Math.min(minX, m.bounds.x);
    minY = Math.min(minY, m.bounds.y);
    maxX = Math.max(maxX, m.bounds.x + m.bounds.w);
    maxY = Math.max(maxY, m.bounds.y + m.bounds.h);
  }
  return { x: minX, y: minY, w: Math.max(1, maxX - minX), h: Math.max(1, maxY - minY) };
});

function workAreaForMonitor(target: string) {
  if (target === "secondary") {
    const sec = safeMonitors.value.find((m) => !m.primary);
    if (sec) return sec.work_area;
  }
  const pri = safeMonitors.value.find((m) => m.primary) || safeMonitors.value[0];
  return pri.work_area;
}

function effectiveDockRect(d: DockContainer) {
  if (d.monitor === "primary" || d.monitor === "secondary") {
    return workAreaForMonitor(d.monitor);
  }
  const pri = workAreaForMonitor("primary");
  return {
    x: d.x ?? pri.x,
    y: d.y ?? pri.y,
    w: d.w && d.w > 0 ? d.w : pri.w,
    h: d.h && d.h > 0 ? d.h : pri.h
  };
}

const activeRect = computed(() => {
  const dock = props.docks[props.activeDockIdx];
  return dock ? effectiveDockRect(dock) : null;
});

function toCanvasPct(r: { x: number; y: number; w: number; h: number }) {
  const b = canvasBounds.value;
  return {
    left: `${((r.x - b.x) / b.w) * 100}%`,
    top: `${((r.y - b.y) / b.h) * 100}%`,
    width: `${(r.w / b.w) * 100}%`,
    height: `${(r.h / b.h) * 100}%`
  };
}

function presetLabel(preset: string): string {
  switch (preset) {
    case "grid":
      return t("groups.presetGrid");
    case "auto":
      return t("groups.presetAuto");
    case "top":
      return t("groups.presetTop");
    case "right":
      return t("groups.presetRight");
    case "dual":
      return t("groups.presetDual");
    case "custom":
      return t("groups.presetCustom");
    default:
      return preset;
  }
}

function dockSlotPreview(d: DockContainer) {
  if (d.account_ids.length === 0) return [];
  const rect = effectiveDockRect(d);
  const restored = shouldRestoreSavedLayout(d.preset, d.layout_json, d.account_ids);
  if (restored) {
    const items = computeSavedLayoutPreviewRects(restored, rect.w, rect.h, DOCK_CHROME);
    return items.map((item) => ({
      key: item.key,
      label: props.labelForAccount(item.key),
      isPrimary: restored.base_preset !== "grid" && item.zone === "center",
      style: {
        left: `${(item.x / rect.w) * 100}%`,
        top: `${(item.y / rect.h) * 100}%`,
        width: `${(item.w / rect.w) * 100}%`,
        height: `${(item.h / rect.h) * 100}%`
      }
    }));
  }
  const preset = d.preset === "custom" ? "auto" : d.preset;
  const res = solvePreset(preset, d.account_ids, rect.w, rect.h, DOCK_CHROME, d.primary_keys || [], DEFAULT_TARGET);
  return res.items.map((item) => ({
    key: item.key,
    label: props.labelForAccount(item.key),
    isPrimary: d.preset !== "grid" && item.zone === "center",
    style: {
      left: `${(item.x / rect.w) * 100}%`,
      top: `${(item.y / rect.h) * 100}%`,
      width: `${(item.w / rect.w) * 100}%`,
      height: `${(item.h / rect.h) * 100}%`
    }
  }));
}

let dragCleanup: (() => void) | undefined;

function startDockDrag(idx: number, mode: "move" | "resize", ev: MouseEvent) {
  const dock = props.docks[idx];
  if (!dock || !canvasRef.value) return;
  ev.preventDefault();
  ev.stopPropagation();
  emit("select-dock", idx);
  dragCleanup?.();

  const startRect = effectiveDockRect(dock);
  const box = canvasRef.value.getBoundingClientRect();
  const b = canvasBounds.value;
  const scaleX = b.w / Math.max(1, box.width);
  const scaleY = b.h / Math.max(1, box.height);
  const startX = ev.clientX;
  const startY = ev.clientY;

  const onMove = (me: MouseEvent) => {
    const dx = Math.round((me.clientX - startX) * scaleX);
    const dy = Math.round((me.clientY - startY) * scaleY);
    if (mode === "move") {
      emit("update-dock-rect", idx, {
        x: Math.max(b.x, Math.min(b.x + b.w - startRect.w, startRect.x + dx)),
        y: Math.max(b.y, Math.min(b.y + b.h - startRect.h, startRect.y + dy)),
        w: startRect.w,
        h: startRect.h
      });
    } else {
      emit("update-dock-rect", idx, {
        x: startRect.x,
        y: startRect.y,
        w: Math.max(480, Math.min(b.x + b.w - startRect.x, startRect.w + dx)),
        h: Math.max(320, Math.min(b.y + b.h - startRect.y, startRect.h + dy))
      });
    }
  };

  const onUp = () => {
    window.removeEventListener("mousemove", onMove);
    window.removeEventListener("mouseup", onUp);
    dragCleanup = undefined;
  };

  window.addEventListener("mousemove", onMove);
  window.addEventListener("mouseup", onUp);
  dragCleanup = onUp;
}

onUnmounted(() => dragCleanup?.());
</script>

<template>
  <div class="card lg-canvas-card">
    <div class="lg-canvas-head">
      <div>
        <b>{{ t("groups.canvasTitle") }}</b>
        <span class="lg-canvas-hint">{{ t("groups.canvasHint") }}</span>
      </div>
      <div class="lg-canvas-tools">
        <span v-if="activeRect" class="mono lg-coord">
          {{ activeRect.x }}, {{ activeRect.y }} · {{ activeRect.w }}×{{ activeRect.h }}
        </span>
        <button type="button" class="ctrl-btn" @click="emit('refresh-monitors')">
          <RefreshCw :size="12" /><span>{{ t("groups.refreshMonitors") }}</span>
        </button>
      </div>
    </div>
    <div ref="canvasRef" class="lg-canvas" :style="{ aspectRatio: `${canvasBounds.w} / ${canvasBounds.h}` }">
      <div v-for="mon in safeMonitors" :key="mon.index" class="lg-mon" :style="toCanvasPct(mon.bounds)">
        <span class="lg-mon-lbl mono">
          {{ mon.primary ? t("groups.monitorPrimary") : t("groups.monitorLabel", { n: mon.index + 1 }) }}
          {{ mon.work_area.w }}×{{ mon.work_area.h }}
        </span>
      </div>
      <div
        v-for="(dock, idx) in docks"
        :key="dock.id"
        class="lg-dock-box"
        :class="{ on: idx === activeDockIdx }"
        :style="toCanvasPct(effectiveDockRect(dock))"
        @mousedown="startDockDrag(idx, 'move', $event)"
      >
        <div class="lg-dock-box-bar">
          <span class="ellipsis">{{ dock.name }}</span>
          <span class="lg-dock-preset">{{ presetLabel(dock.preset) }}</span>
        </div>
        <div class="lg-dock-box-slots">
          <div v-if="dock.account_ids.length === 0" class="lg-empty-dock">{{ t("groups.emptyContainerHint") }}</div>
          <template v-else>
            <div
              v-for="item in dockSlotPreview(dock)"
              :key="item.key"
              class="lg-mini-slot"
              :class="{ primary: item.isPrimary }"
              :style="item.style"
            >
              <span class="lg-mini-slot-inner">
                <Star v-if="item.isPrimary" :size="11" fill="currentColor" class="lg-mini-star" />
                <span class="ellipsis">{{ item.label }}</span>
              </span>
            </div>
          </template>
        </div>
        <div class="lg-dock-resize" @mousedown.stop="startDockDrag(idx, 'resize', $event)" />
      </div>
    </div>
  </div>
</template>

<style scoped>
.lg-canvas-card { padding: 14px 16px; display: flex; flex-direction: column; gap: 10px; }
.lg-canvas-head { display: flex; align-items: center; justify-content: space-between; gap: 10px; flex-wrap: wrap; }
.lg-canvas-head b { font-size: 13px; margin-right: 8px; }
.lg-canvas-hint { font-size: 11.5px; color: var(--faint); }
.lg-canvas-tools { display: flex; align-items: center; gap: 8px; }
.lg-coord { color: var(--acc-text); }
.lg-canvas {
  position: relative; width: 100%; max-height: 300px; border-radius: 10px;
  border: 1px solid var(--line); background: #0c0c0e; overflow: hidden;
}
.lg-mon {
  position: absolute; border: 1px dashed rgba(255, 255, 255, 0.14);
  background: rgba(255, 255, 255, 0.02); pointer-events: none;
}
.lg-mon-lbl { position: absolute; left: 6px; bottom: 4px; font-size: 10px; color: var(--faint); }
.lg-dock-box {
  position: absolute; display: flex; flex-direction: column;
  border: 1px solid color-mix(in srgb, var(--acc) 50%, transparent);
  border-radius: 6px; background: rgba(216, 180, 124, 0.08);
  cursor: move; overflow: hidden;
}
.lg-dock-box.on {
  border-color: var(--acc); background: rgba(216, 180, 124, 0.14);
  box-shadow: 0 0 0 1px color-mix(in srgb, var(--acc) 35%, transparent); z-index: 2;
}
.lg-dock-box-bar {
  display: flex; align-items: center; justify-content: space-between; gap: 6px;
  height: 18px; padding: 0 6px; background: rgba(20, 20, 24, 0.85);
  border-bottom: 1px solid color-mix(in srgb, var(--acc) 30%, transparent);
  font-size: 10px; color: var(--acc-text);
}
.lg-dock-box-slots { position: relative; flex: 1; min-height: 0; }
.lg-dock-preset { flex: none; opacity: 0.85; }
.lg-empty-dock {
  display: grid;
  place-items: center;
  height: 100%;
  padding: 8px;
  text-align: center;
  font-size: 11px;
  color: var(--faint);
}
.lg-mini-slot {
  position: absolute; display: grid; place-items: center; padding: 2px;
  border: 1px solid rgba(216, 180, 124, 0.45); border-radius: 3px;
  background: rgba(16, 16, 18, 0.72); font-size: 10px; color: var(--tx); overflow: hidden;
}
.lg-mini-slot-inner {
  display: inline-flex; align-items: center; gap: 3px; max-width: 100%; min-width: 0;
}
.lg-mini-star { flex: none; }
.lg-mini-slot.primary { border-color: var(--acc); background: rgba(216, 180, 124, 0.22); color: var(--acc-text); font-weight: 600; }
.lg-dock-resize {
  position: absolute; right: 0; bottom: 0; width: 12px; height: 12px; cursor: nwse-resize;
  background: linear-gradient(135deg, transparent 50%, var(--acc) 50%); opacity: 0.75;
}
</style>
