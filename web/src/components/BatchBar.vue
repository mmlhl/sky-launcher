<!-- @summary 1:1 复刻国服底部悬浮毛玻璃批量操作栏 -->
<script setup lang="ts">
import { computed, onUnmounted, ref } from "vue";
import { Play, Square, Trash2, Layers, X } from "lucide-vue-next";
import { NPopconfirm } from "naive-ui";
import { useI18n } from "../i18n";

const props = defineProps<{
  count: number;
  runningCheckedCount: number;
  stoppableCheckedCount?: number;
  deletableCount: number;
  busy: boolean;
}>();

const emit = defineEmits<{
  (e: "select-all"): void;
  (e: "invert"): void;
  (e: "select-running"): void;
  (e: "clear"): void;
  (e: "launch"): void;
  (e: "stop"): void;
  (e: "delete"): void;
}>();

const { t } = useI18n();
const stopCooldown = ref(false);
let stopTimer: number | undefined;

const effectiveStoppableCount = computed(() => props.stoppableCheckedCount ?? props.runningCheckedCount);

function onStopClick() {
  if (stopCooldown.value || effectiveStoppableCount.value <= 0) return;
  stopCooldown.value = true;
  if (stopTimer !== undefined) clearTimeout(stopTimer);
  stopTimer = window.setTimeout(() => {
    stopCooldown.value = false;
    stopTimer = undefined;
  }, 1000);
  emit("stop");
}

onUnmounted(() => {
  if (stopTimer !== undefined) clearTimeout(stopTimer);
});
</script>

<template>
  <Transition name="bbar">
    <div v-if="count" class="bbar">
      <span class="bcount">{{ t("accounts.selectedCount", { n: count }) }}</span>
      <span class="bsep" />
      <button class="bq" @click="emit('select-all')">{{ t("accounts.selectAll") }}</button>
      <button class="bq" @click="emit('invert')">{{ t("accounts.invert") }}</button>
      <button class="bq" @click="emit('select-running')">{{ t("accounts.selectRunning") }}</button>
      <button class="bq" @click="emit('clear')"><X />{{ t("accounts.clearSelect") }}</button>
      <span class="bsep" />
      <button class="bact primary" :disabled="busy" @click="emit('launch')">
        <Play v-if="count === 1" /><Layers v-else />
        {{ count === 1 ? t("accounts.launchOne") : t("accounts.launchSelected") }}
      </button>
      <button
        v-if="runningCheckedCount > 0"
        class="bact"
        :disabled="stopCooldown || effectiveStoppableCount <= 0"
        @click="onStopClick"
      >
        <Square />{{ t("actions.stop") }}
      </button>
      <n-popconfirm
        v-if="deletableCount > 0"
        :positive-text="t('actions.confirm')"
        :negative-text="t('actions.cancel')"
        @positive-click="emit('delete')"
      >
        <template #trigger>
          <button class="bact danger" :disabled="busy"><Trash2 />{{ t("actions.delete") }}</button>
        </template>
        {{ t("accounts.batchDeleteConfirm", { n: deletableCount }) }}
      </n-popconfirm>
    </div>
  </Transition>
</template>

<style scoped>
.bbar {
  position: fixed;
  left: 50%;
  bottom: 20px;
  transform: translateX(-50%);
  z-index: 55;
  display: flex;
  align-items: center;
  gap: 4px;
  max-width: calc(100vw - 24px);
  padding: 7px 10px;
  border: 1px solid rgba(255, 255, 255, 0.14);
  border-radius: 999px;
  background: rgba(23, 23, 27, 0.92);
  backdrop-filter: blur(14px);
  box-shadow: 0 16px 44px rgba(0, 0, 0, 0.5);
  white-space: nowrap;
}
.bcount { padding: 0 8px 0 6px; font-size: 12.5px; font-weight: 600; color: var(--acc); }
.bsep { width: 1px; height: 16px; margin: 0 6px; background: rgba(255, 255, 255, 0.14); }
.bq, .bact {
  display: inline-flex; align-items: center; gap: 5px; height: 28px; padding: 0 10px;
  border: 0; border-radius: 999px; background: transparent; color: #a29d92;
  font-family: inherit; font-size: 12.5px; cursor: pointer;
  transition: background-color 0.15s ease-out, color 0.15s ease-out;
}
.bq svg, .bact svg { width: 12px; height: 12px; }
.bq:hover, .bact:hover:not(:disabled) { background: rgba(255, 255, 255, 0.08); color: #f3f1ea; }
.bact:disabled { opacity: 0.45; cursor: default; }
.bact.primary { background: var(--acc); color: var(--on); font-weight: 600; }
.bact.primary:hover:not(:disabled) { filter: brightness(1.06); background: var(--acc); color: var(--on); }
.bact.danger:hover:not(:disabled) { background: rgba(224, 141, 124, 0.16); color: #e08d7c; }
.bbar-enter-active, .bbar-leave-active { transition: opacity 0.16s ease-out, transform 0.16s ease-out; }
.bbar-enter-from, .bbar-leave-to { opacity: 0; transform: translateX(-50%) translateY(8px); }
</style>
