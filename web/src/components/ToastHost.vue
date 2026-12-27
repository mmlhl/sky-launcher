<!-- @summary 右下角非阻塞浮动 Toast 通知容器（自动避让批量操作栏） -->
<script setup lang="ts">
import { CheckCircle2, AlertCircle, Info, X } from "lucide-vue-next";
import { useToast } from "../composables/useToast";

defineProps<{
  lifted?: boolean;
}>();

const { toasts, dismiss } = useToast();
</script>

<template>
  <div class="toast-stack" :class="{ lifted }">
    <transition-group name="toast">
      <div v-for="item in toasts" :key="item.id" class="toast-item" :class="item.kind">
        <CheckCircle2 v-if="item.kind === 'success'" :size="15" class="icon ok" />
        <AlertCircle v-else-if="item.kind === 'error'" :size="15" class="icon err" />
        <Info v-else :size="15" class="icon info" />
        <span class="toast-text">{{ item.text }}</span>
        <button type="button" class="toast-close" @click="dismiss(item.id)">
          <X :size="12" />
        </button>
      </div>
    </transition-group>
  </div>
</template>

<style scoped>
.toast-stack {
  position: fixed;
  right: 20px;
  bottom: 20px;
  z-index: 70;
  display: flex;
  flex-direction: column;
  gap: 8px;
  max-width: 340px;
  pointer-events: none;
  transition: bottom 0.16s ease-out;
}
.toast-stack.lifted {
  bottom: 76px;
}
.toast-item {
  pointer-events: auto;
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 9px 12px;
  background: rgba(23, 23, 27, 0.94);
  backdrop-filter: blur(12px);
  border: 1px solid var(--line2);
  border-radius: 10px;
  box-shadow: 0 10px 28px rgba(0, 0, 0, 0.45);
  font-size: 12.5px;
  color: var(--tx);
}
.toast-item.error { border-color: rgba(224, 141, 124, 0.45); }
.icon { flex-shrink: 0; }
.icon.ok { color: var(--ok); }
.icon.err { color: var(--bad); }
.icon.info { color: var(--acc); }
.toast-text { flex: 1; word-break: break-word; }
.toast-close { border: none; background: transparent; color: var(--faint); cursor: pointer; padding: 2px; display: flex; }
.toast-close:hover { color: var(--tx); }
.toast-enter-active, .toast-leave-active { transition: all 0.16s ease-out; }
.toast-enter-from, .toast-leave-to { opacity: 0; transform: translateY(8px); }
</style>
