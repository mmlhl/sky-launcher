<!-- @summary 统一毛玻璃暗色同 UUID 重复账号即时合并确认弹层 -->
<script setup lang="ts">
import { onMounted, onUnmounted } from "vue";
import { GitMerge, X } from "lucide-vue-next";
import type { Account, DuplicateRef } from "../api/client";
import { useI18n } from "../i18n";
import { useMask } from "../composables/useMask";

const props = defineProps<{
  show: boolean;
  newAccount: Account | null;
  duplicateOf: DuplicateRef | null;
  busy: boolean;
}>();

const emit = defineEmits<{
  (e: "update:show", v: boolean): void;
  (e: "merge", targetId: string, sourceId: string): void;
}>();

const { t } = useI18n();
const { maskText } = useMask();

function close() {
  if (props.busy) return;
  emit("update:show", false);
}

function confirmMerge() {
  if (props.busy || !props.duplicateOf || !props.newAccount) return;
  emit("merge", props.duplicateOf.id, props.newAccount.id);
}

function onEsc(e: KeyboardEvent) {
  if (props.show && !props.busy && e.key === "Escape") close();
}

onMounted(() => window.addEventListener("keydown", onEsc));
onUnmounted(() => window.removeEventListener("keydown", onEsc));
</script>

<template>
  <div v-if="show && newAccount && duplicateOf" class="mask" @click.self="close">
    <div class="modal compact" role="dialog" aria-modal="true">
      <header class="mhead">
        <div class="mhead-title">
          <b>{{ t("accounts.dupModalTitle") }}</b>
        </div>
        <button type="button" class="mclose" :disabled="busy" @click="close"><X :size="16" /></button>
      </header>
      <div class="content-pane" style="gap: 12px">
        <p class="desc">
          {{ t("accounts.dupModalBody", { channel: newAccount.channel, target: maskText(duplicateOf.label) }) }}
        </p>
        <div class="card">
          <div class="srow">
            <div class="srow-meta">
              <div class="srow-title">
                <span>{{ maskText(duplicateOf.label) }}</span>
                <span class="pill ok">{{ t("accounts.primaryBadge") }}</span>
              </div>
              <div class="srow-desc">+ {{ newAccount.channel }} ({{ maskText(newAccount.label) }})</div>
            </div>
            <GitMerge :size="16" class="merge-ico" />
          </div>
        </div>
      </div>
      <footer class="mfoot">
        <button type="button" class="ctrl-btn" :disabled="busy" @click="close">{{ t("accounts.dupSkip") }}</button>
        <button type="button" class="primary-btn" :disabled="busy" @click="confirmMerge">{{ t("accounts.dupMergeNow") }}</button>
      </footer>
    </div>
  </div>
</template>

<style scoped>
.desc { margin: 0; font-size: 13px; color: var(--dim); line-height: 1.55; }
.merge-ico { flex: none; color: var(--acc-text); }
</style>
