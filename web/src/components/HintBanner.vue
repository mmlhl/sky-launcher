<!-- @summary 顶部居中轻量上下文提示条（支持单条胶囊展示、多条自动折叠与按签名关闭记忆） -->
<script lang="ts">
export interface HintBannerItem {
  id: string;
  tone: "warn" | "info";
  message: string;
  actionLabel?: string;
  actionKey: string;
  payload?: string;
}
</script>

<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { AlertTriangle, ChevronDown, ChevronUp, Info, X } from "lucide-vue-next";
import { useI18n } from "../i18n";

const props = defineProps<{
  items: HintBannerItem[];
}>();

const emit = defineEmits<{
  action: [item: HintBannerItem];
}>();

const { t } = useI18n();

const dismissedSignature = ref<string | null>(null);
const expanded = ref(false);

const signature = computed(() => props.items.map((item) => `${item.id}:${item.message}`).join("|"));

watch(signature, (next, prev) => {
  if (next !== prev) {
    expanded.value = false;
  }
});

const visible = computed(() => {
  if (props.items.length === 0) return false;
  return dismissedSignature.value !== signature.value;
});

const hasWarn = computed(() => props.items.some((item) => item.tone === "warn"));

function dismissCurrent() {
  dismissedSignature.value = signature.value;
  expanded.value = false;
}
</script>

<template>
  <Transition name="hint-slide">
    <div v-if="visible" class="hint-anchor" role="status" aria-live="polite">
      <!-- 单条提示：轻量胶囊条 -->
      <div v-if="items.length === 1" class="hint-pill" :class="items[0].tone">
        <AlertTriangle v-if="items[0].tone === 'warn'" :size="14" class="hint-ico warn" />
        <Info v-else :size="14" class="hint-ico info" />
        <span class="hint-msg">{{ items[0].message }}</span>
        <button
          v-if="items[0].actionLabel"
          type="button"
          class="hint-act"
          @click="emit('action', items[0])"
        >
          {{ items[0].actionLabel }}
        </button>
        <button type="button" class="hint-close" @click="dismissCurrent">
          <X :size="13" />
        </button>
      </div>

      <!-- 多条提示：默认折叠为单行胶囊，点击展开为圆角卡片列表 -->
      <div v-else-if="!expanded" class="hint-pill" :class="hasWarn ? 'warn' : 'info'">
        <AlertTriangle v-if="hasWarn" :size="14" class="hint-ico warn" />
        <Info v-else :size="14" class="hint-ico info" />
        <span class="hint-msg">{{ t("hints.multiCount", { n: items.length }) }}</span>
        <button type="button" class="hint-act" @click="expanded = true">
          <span>{{ t("hints.expand") }}</span>
          <ChevronDown :size="12" />
        </button>
        <button type="button" class="hint-close" @click="dismissCurrent">
          <X :size="13" />
        </button>
      </div>

      <div v-else class="hint-card">
        <div class="hint-card-head">
          <div class="hint-card-title">
            <AlertTriangle v-if="hasWarn" :size="14" class="hint-ico warn" />
            <Info v-else :size="14" class="hint-ico info" />
            <span>{{ t("hints.multiCount", { n: items.length }) }}</span>
          </div>
          <div class="hint-card-ctrl">
            <button type="button" class="hint-act subtle" @click="expanded = false">
              <span>{{ t("hints.collapse") }}</span>
              <ChevronUp :size="12" />
            </button>
            <button type="button" class="hint-close" @click="dismissCurrent">
              <X :size="13" />
            </button>
          </div>
        </div>
        <div class="hint-card-list">
          <div v-for="item in items" :key="item.id" class="hint-row" :class="item.tone">
            <AlertTriangle v-if="item.tone === 'warn'" :size="13" class="hint-ico warn" />
            <Info v-else :size="13" class="hint-ico info" />
            <span class="hint-row-msg">{{ item.message }}</span>
            <button
              v-if="item.actionLabel"
              type="button"
              class="hint-act"
              @click="emit('action', item)"
            >
              {{ item.actionLabel }}
            </button>
          </div>
        </div>
      </div>
    </div>
  </Transition>
</template>

<style scoped>
.hint-anchor {
  position: fixed;
  top: 12px;
  left: 50%;
  transform: translateX(-50%);
  z-index: 50;
  max-width: min(620px, calc(100vw - 120px));
  pointer-events: none;
}

.hint-pill {
  pointer-events: auto;
  display: inline-flex;
  align-items: center;
  gap: 8px;
  max-width: 100%;
  padding: 6px 10px 6px 12px;
  border-radius: 999px;
  border: 1px solid rgba(255, 255, 255, 0.14);
  background: rgba(20, 20, 24, 0.92);
  backdrop-filter: blur(14px);
  box-shadow: 0 12px 32px rgba(0, 0, 0, 0.45);
  font-size: 12.5px;
  color: var(--tx);
}

.hint-pill.warn {
  border-color: rgba(232, 180, 92, 0.34);
}

.hint-pill.info {
  border-color: rgba(216, 180, 124, 0.28);
}

.hint-ico {
  flex: none;
}
.hint-ico.warn {
  color: var(--warn, #f0c272);
}
.hint-ico.info {
  color: var(--acc-text);
}

.hint-msg {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.hint-act {
  flex: none;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  height: 24px;
  padding: 0 9px;
  border-radius: 999px;
  border: 1px solid rgba(216, 180, 124, 0.36);
  background: rgba(216, 180, 124, 0.14);
  color: var(--acc-text);
  font-family: inherit;
  font-size: 11.5px;
  font-weight: 500;
  white-space: nowrap;
  cursor: pointer;
  transition: background-color 0.15s ease-out, border-color 0.15s ease-out;
}

.hint-act:hover {
  background: rgba(216, 180, 124, 0.24);
  border-color: rgba(216, 180, 124, 0.6);
}

.hint-act.subtle {
  border-color: var(--line2);
  background: rgba(255, 255, 255, 0.04);
  color: var(--dim);
}
.hint-act.subtle:hover {
  background: rgba(255, 255, 255, 0.09);
  color: var(--tx);
}

.hint-close {
  flex: none;
  display: grid;
  place-items: center;
  width: 22px;
  height: 22px;
  border: 0;
  border-radius: 999px;
  background: transparent;
  color: var(--faint);
  cursor: pointer;
  transition: background-color 0.15s ease-out, color 0.15s ease-out;
}

.hint-close:hover {
  background: rgba(255, 255, 255, 0.08);
  color: var(--tx);
}

.hint-card {
  pointer-events: auto;
  width: min(540px, calc(100vw - 120px));
  border-radius: 14px;
  border: 1px solid rgba(255, 255, 255, 0.12);
  background: rgba(20, 20, 24, 0.95);
  backdrop-filter: blur(16px);
  box-shadow: 0 18px 46px rgba(0, 0, 0, 0.55);
  overflow: hidden;
}

.hint-card-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 9px 10px 9px 14px;
  border-bottom: 1px solid var(--line);
}

.hint-card-title {
  display: flex;
  align-items: center;
  gap: 7px;
  font-size: 12.5px;
  font-weight: 600;
  color: var(--tx);
}

.hint-card-ctrl {
  display: flex;
  align-items: center;
  gap: 6px;
}

.hint-card-list {
  display: flex;
  flex-direction: column;
  max-height: 240px;
  overflow-y: auto;
}

.hint-row {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 9px 12px 9px 14px;
  font-size: 12.5px;
  color: var(--tx);
}

.hint-row + .hint-row {
  border-top: 1px solid var(--line);
}

.hint-row-msg {
  flex: 1;
  min-width: 0;
  line-height: 1.45;
  word-break: break-word;
}

.hint-slide-enter-active,
.hint-slide-leave-active {
  transition: opacity 0.16s ease-out, transform 0.16s ease-out;
}
.hint-slide-enter-from,
.hint-slide-leave-to {
  opacity: 0;
  transform: translateX(-50%) translateY(-8px);
}
</style>
