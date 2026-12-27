<!-- @summary 多开窗口排列几何预览缩略图（16:9 暗色显示器画布与编号窗口矩形） -->
<script setup lang="ts">
import { computed } from "vue";
import type { WindowRect, WorkArea } from "../api/client";
import { useI18n } from "../i18n";

const props = defineProps<{
  workArea?: WorkArea | null;
  rects: WindowRect[];
  fullscreen?: boolean;
  count?: number;
}>();

const { t } = useI18n();

const area = computed<WorkArea>(() => {
  if (props.workArea && props.workArea.w > 0 && props.workArea.h > 0) {
    return props.workArea;
  }
  return { x: 0, y: 0, w: 1920, h: 1040 };
});

const scaledRects = computed(() => {
  const wa = area.value;
  return (props.rects || []).map((r, idx) => {
    const left = Math.max(0, Math.min(100, ((r.x - wa.x) / wa.w) * 100));
    const top = Math.max(0, Math.min(100, ((r.y - wa.y) / wa.h) * 100));
    const width = Math.max(4, Math.min(100 - left, (r.w / wa.w) * 100));
    const height = Math.max(6, Math.min(100 - top, (r.h / wa.h) * 100));
    return {
      index: idx + 1,
      style: {
        left: `${left}%`,
        top: `${top}%`,
        width: `${width}%`,
        height: `${height}%`,
        zIndex: idx + 1
      }
    };
  });
});
</script>

<template>
  <div class="monitor">
    <div class="monitor-grid" />
    <div v-if="fullscreen" class="fs-fallback">
      <div class="win-box fs-box">
        <div class="win-titlebar" />
        <span class="win-num">{{ t("multiLaunch.fullscreenPreview", { n: count || scaledRects.length || 1 }) }}</span>
      </div>
    </div>
    <template v-else-if="scaledRects.length > 0">
      <div
        v-for="item in scaledRects"
        :key="item.index"
        class="win-box"
        :style="item.style"
      >
        <div class="win-titlebar" />
        <span class="win-num tabular">{{ item.index }}</span>
      </div>
    </template>
  </div>
</template>

<style scoped>
.monitor {
  position: relative;
  width: 100%;
  max-width: 320px;
  margin: 0 auto;
  aspect-ratio: 16 / 9;
  border-radius: 8px;
  background: #101012;
  border: 1px solid var(--line);
  overflow: hidden;
  box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.03);
}

.monitor-grid {
  position: absolute;
  inset: 0;
  background-image:
    linear-gradient(to right, rgba(255, 255, 255, 0.025) 1px, transparent 1px),
    linear-gradient(to bottom, rgba(255, 255, 255, 0.025) 1px, transparent 1px);
  background-size: 25% 25%;
  pointer-events: none;
}

.win-box {
  position: absolute;
  display: flex;
  flex-direction: column;
  border-radius: 4px;
  background: rgba(216, 180, 124, 0.14);
  border: 1px solid rgba(216, 180, 124, 0.45);
  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.45);
  backdrop-filter: blur(2px);
  overflow: hidden;
  transition: all 0.18s ease-out;
}

.win-titlebar {
  flex: none;
  height: 4px;
  background: rgba(216, 180, 124, 0.16);
  border-bottom: 1px solid rgba(216, 180, 124, 0.3);
}

.win-num {
  flex: 1;
  display: grid;
  place-items: center;
  font-size: 11px;
  font-weight: 600;
  color: var(--acc-text);
  text-shadow: 0 1px 3px rgba(0, 0, 0, 0.75);
  line-height: 1;
}

.fs-fallback {
  position: absolute;
  inset: 6px;
}

.fs-box {
  inset: 0;
}
</style>
