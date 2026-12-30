<!-- @summary 停靠容器单游戏槽位卡片（24px 独立标题栏：聚焦、设主位、拆出分窗、关闭单游戏与拖拽快照） -->
<script setup lang="ts">
import { ArrowUpRight, Star, X } from "lucide-vue-next";
import type { DockSlotInfo } from "../api/client";
import { useI18n } from "../i18n";
import ChannelIcon from "../components/ChannelIcon.vue";

defineProps<{
  slot: DockSlotInfo;
  index: number;
  zone: "top" | "center" | "right";
  zoneBadge?: string;
  editMode: boolean;
  primary: boolean;
  active?: boolean;
  canPromote: boolean;
  canDetach: boolean;
  busy: boolean;
  showSnapshot: boolean;
  snapshotSrc: string;
}>();

const emit = defineEmits<{
  focus: [slot: DockSlotInfo];
  promote: [accountId: string];
  detach: [slot: DockSlotInfo];
  closeGame: [slot: DockSlotInfo];
}>();

const { t } = useI18n();
</script>

<template>
  <div class="slot-card" :class="{ editing: editMode, primary, active }">
    <div class="slot-head" @mousedown.prevent @click="emit('focus', slot)">
      <span v-if="active" class="slot-active-dot" />
      <ChannelIcon v-if="slot.channel" :channel="slot.channel" :size="12" class="slot-ch-ico" />
      <span class="slot-name ellipsis">
        <template v-if="editMode">{{ zoneBadge || `#${index + 1}` }} · </template>{{ slot.label }}
      </span>
      <div class="slot-actions" @mousedown.stop.prevent @click.stop>
        <button
          v-if="primary || canPromote"
          type="button"
          class="slot-ico slot-star"
          :class="{ on: primary, clickable: canPromote && !primary }"
          :title="primary ? t('dock.currentPrimary') : t('dock.makePrimary')"
          @click="canPromote && !primary && emit('promote', slot.account_id)"
        >
          <Star :size="11" :fill="primary ? 'currentColor' : 'none'" />
        </button>
        <button
          v-if="canDetach"
          type="button"
          class="slot-ico slot-detach"
          :class="{ 'always-bright': editMode }"
          :disabled="busy"
          :title="t('dock.detachSlot')"
          @click="emit('detach', slot)"
        >
          <ArrowUpRight :size="12" />
        </button>
        <button
          type="button"
          class="slot-ico slot-close"
          :disabled="busy"
          :title="t('dock.closeGame')"
          @click="emit('closeGame', slot)"
        >
          <X :size="12" />
        </button>
      </div>
    </div>

    <div
      class="slot-viewport"
      :data-slot-pid="slot.pid"
      :data-slot-key="slot.account_id"
      :data-slot-zone="zone"
    >
      <img v-if="showSnapshot" class="slot-snapshot" :src="snapshotSrc" alt="" />
      <span v-else class="slot-hole-hint">{{ t("dock.mockSlotHint") }}</span>
    </div>
  </div>
</template>

<style scoped>
.slot-card {
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  border: 1px solid var(--line);
  border-radius: 6px;
  background: #101012;
  overflow: hidden;
  transition: border-color 0.24s cubic-bezier(0.4, 0, 0.2, 1);
}
.slot-card.primary {
  border-color: rgba(216, 180, 124, 0.2);
}
.slot-card.active {
  border-color: rgba(216, 180, 124, 0.48);
}
.slot-card.editing {
  border-style: dashed;
  border-color: rgba(216, 180, 124, 0.36);
}

.slot-head {
  flex: none;
  height: 24px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  padding: 0 5px 0 8px;
  background: #141418;
  border-bottom: 1px solid var(--line);
  cursor: pointer;
  transition: background-color 0.24s cubic-bezier(0.4, 0, 0.2, 1), border-color 0.24s cubic-bezier(0.4, 0, 0.2, 1);
}
.slot-head:hover {
  background: #19191f;
}
.slot-card.active .slot-head {
  background: linear-gradient(90deg, rgba(216, 180, 124, 0.24) 0%, rgba(216, 180, 124, 0.1) 100%);
  border-bottom-color: rgba(216, 180, 124, 0.38);
}
.slot-card.active .slot-head:hover {
  background: linear-gradient(90deg, rgba(216, 180, 124, 0.3) 0%, rgba(216, 180, 124, 0.14) 100%);
}

.slot-active-dot {
  flex: none;
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: #f6d598;
  box-shadow: 0 0 6px rgba(246, 213, 152, 0.85);
}

.slot-name {
  flex: 1;
  min-width: 0;
  font-size: 11.5px;
  font-weight: 500;
  color: var(--tx);
  line-height: 1;
}
.slot-card.active .slot-name {
  color: #fbe8c5;
  font-weight: 600;
}
.slot-card.active .slot-ch-ico {
  color: #f6d598;
}

.slot-ch-ico {
  color: var(--dim);
}

.slot-actions {
  flex: none;
  display: flex;
  align-items: center;
  gap: 2px;
}

.slot-ico {
  display: grid;
  place-items: center;
  width: 18px;
  height: 18px;
  padding: 0;
  border: 0;
  border-radius: 4px;
  background: transparent;
  color: var(--faint);
  cursor: pointer;
  transition: background-color 0.12s ease, color 0.12s ease, opacity 0.12s ease;
}
.slot-ico:disabled {
  opacity: 0.4;
  cursor: default;
}

.slot-star {
  opacity: 0.45;
}
.slot-star.on {
  opacity: 1;
  color: var(--acc);
  cursor: default;
}
.slot-star:not(.on):hover {
  opacity: 1;
  color: var(--acc);
  background: rgba(216, 180, 124, 0.12);
}

.slot-detach {
  opacity: 0.52;
}
.slot-head:hover .slot-detach,
.slot-detach.always-bright {
  opacity: 0.92;
}
.slot-detach:hover:not(:disabled) {
  opacity: 1;
  color: var(--acc-text);
  background: rgba(216, 180, 124, 0.14);
}

.slot-close {
  opacity: 0.65;
}
.slot-head:hover .slot-close {
  opacity: 0.95;
}
.slot-close:hover:not(:disabled) {
  opacity: 1;
  color: var(--bad);
  background: var(--badbg);
}

.slot-viewport {
  position: relative;
  flex: 1;
  min-height: 0;
  display: grid;
  place-items: center;
  background: #08080a;
  overflow: hidden;
}
.slot-snapshot {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}
.slot-hole-hint {
  font-size: 11px;
  color: rgba(255, 255, 255, 0.14);
  pointer-events: none;
}
</style>
