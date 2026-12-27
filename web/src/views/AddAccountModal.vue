<!-- @summary 统一毛玻璃暗色 OAuth 首次添加与备用渠道绑定弹层（双列渠道网格） -->
<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from "vue";
import { X } from "lucide-vue-next";
import { useI18n } from "../i18n";

const props = defineProps<{
  show: boolean;
  busy: boolean;
  mode?: "add" | "bind";
  boundChannels?: string[];
  linkedChannels?: string[];
}>();

const emit = defineEmits<{
  (e: "update:show", v: boolean): void;
  (e: "submit", channel: string): void;
}>();

const { t } = useI18n();
const channel = ref("Google");
const channels = ["Google", "Apple", "Facebook", "Huawei", "Nintendo", "Sony", "Twitch"];

function isBound(ch: string): boolean {
  return props.mode === "bind" && (props.boundChannels || []).includes(ch);
}

function isCloudLinked(ch: string): boolean {
  return props.mode === "bind" && !isBound(ch) && (props.linkedChannels || []).includes(ch);
}

// 打开弹层时自动选中第一个可用渠道
function pickFirstAvailable() {
  const first = channels.find((ch) => !isBound(ch));
  channel.value = first || "";
}

watch(() => props.show, (open) => {
  if (open) pickFirstAvailable();
});

function close() {
  if (props.busy) return;
  emit("update:show", false);
}

function submit() {
  if (props.busy || !channel.value || isBound(channel.value)) return;
  emit("submit", channel.value);
}

function onEsc(e: KeyboardEvent) {
  if (props.show && !props.busy && e.key === "Escape") close();
}

onMounted(() => window.addEventListener("keydown", onEsc));
onUnmounted(() => window.removeEventListener("keydown", onEsc));
</script>

<template>
  <div v-if="show" class="mask" @click.self="close">
    <div class="modal compact" role="dialog" aria-modal="true">
      <header class="mhead">
        <div class="mhead-title">
          <b>{{ mode === "bind" ? t("accounts.bindTitle") : t("accounts.addTitle") }}</b>
        </div>
        <button type="button" class="mclose" :disabled="busy" @click="close"><X :size="16" /></button>
      </header>
      <div class="content-pane" style="gap: 14px">
        <p class="subdesc">{{ mode === "bind" ? t("accounts.bindDesc") : t("accounts.addDesc") }}</p>
        <div class="field">
          <span class="field-lbl">{{ t("accounts.channelLabel") }}</span>
          <div class="ch-grid">
            <button
              v-for="ch in channels"
              :key="ch"
              type="button"
              class="ch-chip"
              :class="{ active: channel === ch }"
              :disabled="busy || isBound(ch)"
              @click="channel = ch"
            >
              {{ ch }}<span v-if="isCloudLinked(ch)" class="ch-sub"> · {{ t("accounts.cloudLinkedShort") }}</span>
            </button>
          </div>
        </div>
        <p v-if="busy" class="oauth-hint">{{ t("accounts.waitingOAuth") }}</p>
      </div>
      <footer class="mfoot">
        <button type="button" class="ctrl-btn" :disabled="busy" @click="close">{{ t("actions.cancel") }}</button>
        <button type="button" class="primary-btn" :disabled="busy || !channel" @click="submit">
          {{ mode === "bind" ? t("actions.add") : t("actions.login") }}
        </button>
      </footer>
    </div>
  </div>
</template>

<style scoped>
.subdesc { margin: 0; font-size: 12.5px; color: var(--dim); line-height: 1.5; }
.field { display: flex; flex-direction: column; gap: 6px; }
.field-lbl { font-size: 12px; color: var(--dim); }
.ch-grid { display: grid; grid-template-columns: repeat(2, 1fr); gap: 8px; }
.ch-chip {
  height: 36px; border-radius: 9px; border: 1px solid var(--line); background: rgba(255, 255, 255, 0.025);
  color: var(--dim); font-family: inherit; font-size: 13px; font-weight: 500; cursor: pointer; transition: all 0.14s ease-out;
}
.ch-chip:hover:not(:disabled) { border-color: var(--line2); color: var(--tx); }
.ch-chip.active { border-color: rgba(216, 180, 124, 0.55); background: rgba(216, 180, 124, 0.14); color: var(--acc-text); font-weight: 600; }
.ch-chip:disabled { opacity: 0.4; cursor: default; }
.ch-sub { font-size: 11px; font-weight: 400; color: var(--faint); }
.oauth-hint { margin: 0; font-size: 12px; color: var(--acc-text); line-height: 1.4; }
</style>
