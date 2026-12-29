<!-- @summary 统一毛玻璃暗色单账号备注与画质/帧率/自动进服偏好设置弹层 -->
<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from "vue";
import { Save, X } from "lucide-vue-next";
import type { Account, AccountPatch } from "../api/client";
import { useI18n } from "../i18n";

const props = defineProps<{
  show: boolean;
  account: Account | null;
  busy: boolean;
}>();

const emit = defineEmits<{
  (e: "update:show", v: boolean): void;
  (e: "save", id: string, patch: AccountPatch): void;
}>();

const { t } = useI18n();
const label = ref("");
const displayMode = ref("");
const qualityMode = ref("");
const qualityFps = ref(0);
const autoEnterMode = ref<"" | "on" | "off">("");

watch(
  () => [props.show, props.account] as const,
  ([open, acc]) => {
    if (open && acc) {
      label.value = acc.label;
      displayMode.value = acc.display_mode || "";
      qualityMode.value = acc.quality_mode || "";
      qualityFps.value = acc.quality_fps || 0;
      autoEnterMode.value = acc.auto_enter_mode || "";
    }
  },
  { immediate: true }
);

function close() { emit("update:show", false); }
function submit() {
  if (!props.account || !label.value.trim()) return;
  emit("save", props.account.id, {
    label: label.value.trim(),
    display_mode: displayMode.value,
    quality_mode: qualityMode.value,
    quality_fps: qualityFps.value,
    auto_enter_mode: autoEnterMode.value
  });
}
function onEsc(e: KeyboardEvent) { if (props.show && e.key === "Escape") close(); }
onMounted(() => window.addEventListener("keydown", onEsc));
onUnmounted(() => window.removeEventListener("keydown", onEsc));
</script>

<template>
  <div v-if="show" class="mask" @click.self="close">
    <div class="modal compact" role="dialog" aria-modal="true">
      <header class="mhead">
        <div class="mhead-title"><b>{{ t("accounts.editAccount") }}</b></div>
        <button type="button" class="mclose" @click="close"><X :size="16" /></button>
      </header>
      <div class="content-pane" style="gap: 12px">
        <label class="field">
          <span>{{ t("accounts.renameLabel") }}</span>
          <input v-model="label" class="ctrl-inp" maxlength="24" :placeholder="t('accounts.labelPlaceholder')" />
        </label>
        <label class="field">
          <span>{{ t("prefs.displayMode") }}</span>
          <select v-model="displayMode" class="ctrl-sel">
            <option value="">{{ t("prefs.displayFollow") }}</option>
            <option value="window">{{ t("prefs.displayWindow") }}</option>
            <option value="fullscreen">{{ t("prefs.displayFullscreen") }}</option>
          </select>
        </label>
        <div class="grid-2">
          <label class="field">
            <span>{{ t("prefs.qualityMode") }}</span>
            <select v-model="qualityMode" class="ctrl-sel">
              <option value="">{{ t("prefs.qualityFollow") }}</option>
              <option value="LowPower">{{ t("prefs.qualityLowPower") }}</option>
              <option value="Default">{{ t("prefs.qualityDefault") }}</option>
              <option value="HighQuality">{{ t("prefs.qualityHigh") }}</option>
              <option value="Presentation">{{ t("prefs.qualityPresentation") }}</option>
            </select>
          </label>
          <label class="field">
            <span>{{ t("prefs.fpsLabel") }}</span>
            <select v-model="qualityFps" class="ctrl-sel">
              <option :value="0">{{ t("prefs.qualityFollow") }}</option>
              <option :value="30">30 FPS</option>
              <option :value="60">60 FPS</option>
              <option :value="120">120 FPS</option>
            </select>
          </label>
        </div>
        <label class="field">
          <span>{{ t("prefs.autoEnter") }}</span>
          <select v-model="autoEnterMode" class="ctrl-sel">
            <option value="">{{ t("prefs.autoEnterFollow") }}</option>
            <option value="on">{{ t("prefs.autoEnterOn") }}</option>
            <option value="off">{{ t("prefs.autoEnterOff") }}</option>
          </select>
        </label>
      </div>
      <footer class="mfoot">
        <button type="button" class="ctrl-btn" @click="close">{{ t("actions.cancel") }}</button>
        <button type="button" class="primary-btn" :disabled="busy || !label.trim()" @click="submit">
          <Save :size="13" /><span>{{ t("actions.save") }}</span>
        </button>
      </footer>
    </div>
  </div>
</template>

<style scoped>
.field { display: flex; flex-direction: column; gap: 5px; font-size: 12px; color: var(--dim); }
.grid-2 { display: grid; grid-template-columns: 1fr 1fr; gap: 10px; }
</style>
