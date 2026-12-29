<!-- @summary 无边框主窗口自绘深色标题栏：支持平滑拖动、双击最大化、原生三键与状态同步 -->
<script setup lang="ts">
import { onMounted, onUnmounted } from "vue";
import { Copy, Minus, Square, X } from "lucide-vue-next";
import AppLogo from "./AppLogo.vue";
import { windowControl, windowDrag, windowState } from "../api/client";
import { useI18n } from "../i18n";

const props = defineProps<{
  zoomed: boolean;
}>();

const emit = defineEmits<{
  "update:zoomed": [v: boolean];
}>();

const { t } = useI18n();

let resizeTimer: number | undefined;

async function syncWindowState() {
  try {
    const res = await windowState();
    if (res && typeof res.zoomed === "boolean") {
      emit("update:zoomed", res.zoomed);
    }
  } catch {}
}

function onWindowResize() {
  if (resizeTimer !== undefined) clearTimeout(resizeTimer);
  resizeTimer = window.setTimeout(() => {
    resizeTimer = undefined;
    void syncWindowState();
  }, 60);
}

function onDragStart(e: MouseEvent) {
  if (e.button !== 0) return;
  const target = e.target as HTMLElement | null;
  if (target?.closest("button")) return;
  e.preventDefault();
  window.getSelection()?.removeAllRanges();
  void windowDrag().catch(() => {});
}

async function onDblClick(e: MouseEvent) {
  const target = e.target as HTMLElement | null;
  if (target?.closest("button")) return;
  e.preventDefault();
  window.getSelection()?.removeAllRanges();
  await onControl("max");
}

async function onControl(action: "min" | "max" | "close") {
  try {
    const res = await windowControl(action);
    if (res && typeof res.zoomed === "boolean") {
      emit("update:zoomed", res.zoomed);
    }
  } catch {}
}

onMounted(() => {
  void syncWindowState();
  window.addEventListener("resize", onWindowResize);
});

onUnmounted(() => {
  if (resizeTimer !== undefined) clearTimeout(resizeTimer);
  window.removeEventListener("resize", onWindowResize);
});
</script>

<template>
  <header class="titlebar" @mousedown="onDragStart" @dblclick="onDblClick">
    <div class="tb-brand">
      <AppLogo :size="16" variant="badge" />
      <span class="tb-name">Sky Launcher</span>
    </div>

    <div class="tb-controls">
      <button
        type="button"
        class="tb-win-btn"
        :title="t('window.minimize')"
        :aria-label="t('window.minimize')"
        @click="onControl('min')"
      >
        <Minus :size="14" />
      </button>
      <button
        type="button"
        class="tb-win-btn"
        :title="props.zoomed ? t('window.restore') : t('window.maximize')"
        :aria-label="props.zoomed ? t('window.restore') : t('window.maximize')"
        @click="onControl('max')"
      >
        <Copy v-if="props.zoomed" :size="12" />
        <Square v-else :size="12" />
      </button>
      <button
        type="button"
        class="tb-win-btn tb-win-close"
        :title="t('window.close')"
        :aria-label="t('window.close')"
        @click="onControl('close')"
      >
        <X :size="14" />
      </button>
    </div>
  </header>
</template>

<style scoped>
.titlebar {
  position: relative;
  z-index: 120;
  flex: none;
  height: 36px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  background: #0b0b0d;
  border-bottom: 1px solid rgba(255, 255, 255, 0.06);
  user-select: none;
  -webkit-user-select: none;
  cursor: default;
}

.tb-brand {
  display: flex;
  align-items: center;
  gap: 8px;
  padding-left: 12px;
  min-width: 0;
}

.tb-name {
  font-size: 12.5px;
  color: #a5a29c;
  letter-spacing: 0.02em;
  line-height: 1;
}

.tb-controls {
  display: flex;
  align-items: center;
  flex: none;
  height: 36px;
}

.tb-win-btn {
  display: grid;
  place-items: center;
  width: 46px;
  height: 36px;
  border: 0;
  padding: 0;
  background: transparent;
  color: #a5a29c;
  cursor: default;
  transition: background-color 0.12s ease, color 0.12s ease;
}

.tb-win-btn:hover {
  background: rgba(255, 255, 255, 0.08);
  color: #f4f2ef;
}

.tb-win-btn.tb-win-close:hover {
  background: #c0392b;
  color: #ffffff;
}
</style>
