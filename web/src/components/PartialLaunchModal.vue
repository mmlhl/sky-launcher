<!-- @summary 统一毛玻璃暗色多开部分失败跳过确认弹层 -->
<script setup lang="ts">
import { onMounted, onUnmounted } from "vue";
import { X } from "lucide-vue-next";
import type { LaunchFailure } from "../api/client";
import { useI18n } from "../i18n";

const props = defineProps<{
  show: boolean;
  failed: LaunchFailure[];
  readyCount: number;
  busy: boolean;
}>();

const emit = defineEmits<{
  (e: "update:show", v: boolean): void;
  (e: "confirm-skip"): void;
}>();

const { t } = useI18n();
function close() { emit("update:show", false); }
function onEsc(e: KeyboardEvent) { if (props.show && e.key === "Escape") close(); }
onMounted(() => window.addEventListener("keydown", onEsc));
onUnmounted(() => window.removeEventListener("keydown", onEsc));
</script>

<template>
  <div v-if="show" class="mask" @click.self="close">
    <div class="modal compact" role="dialog" aria-modal="true">
      <header class="mhead">
        <div class="mhead-title"><b>{{ t("partial.title") }}</b></div>
        <button type="button" class="mclose" @click="close"><X :size="16" /></button>
      </header>
      <div class="content-pane" style="gap: 10px">
        <p class="desc">{{ t("partial.desc", { n: readyCount }) }}</p>
        <div class="fail-list">
          <div v-for="item in failed" :key="item.id" class="fail-row">
            <div class="fail-head">
              <b>{{ item.label }}</b>
              <span class="pill">{{ item.channel }}</span>
            </div>
            <div class="fail-err">{{ item.error }}</div>
          </div>
        </div>
      </div>
      <footer class="mfoot">
        <button type="button" class="ctrl-btn" @click="close">{{ t("actions.cancel") }}</button>
        <button type="button" class="primary-btn" :disabled="busy" @click="emit('confirm-skip')">{{ t("partial.skipAndLaunch") }}</button>
      </footer>
    </div>
  </div>
</template>

<style scoped>
.desc { margin: 0; font-size: 13px; color: var(--dim); }
.fail-list { display: flex; flex-direction: column; gap: 8px; max-height: 220px; overflow-y: auto; }
.fail-row { padding: 10px 12px; border-radius: 10px; background: rgba(255, 255, 255, 0.03); border: 1px solid rgba(224, 141, 124, 0.35); }
.fail-head { display: flex; align-items: center; justify-content: space-between; margin-bottom: 4px; font-size: 13px; }
.fail-err { font-size: 12px; color: var(--bad); word-break: break-word; }
</style>
