<!-- @summary 用户协议与免责声明毛玻璃弹窗（支持首次强确认与设置内随时复阅两种模式） -->
<script setup lang="ts">
import { onMounted, onUnmounted } from "vue";
import { AlertTriangle, Check, LogOut, ShieldCheck, Trash2, X } from "lucide-vue-next";
import { useI18n } from "../i18n";

const props = defineProps<{
  open: boolean;
  mandatory?: boolean;
  submitting?: boolean;
}>();

const emit = defineEmits<{
  accept: [];
  decline: [];
  close: [];
}>();

const { t } = useI18n();

function onMaskClick() {
  if (props.mandatory || props.submitting) return;
  emit("close");
}

function onEsc(e: KeyboardEvent) {
  if (!props.open || props.mandatory || props.submitting) return;
  if (e.key === "Escape") emit("close");
}

onMounted(() => window.addEventListener("keydown", onEsc));
onUnmounted(() => window.removeEventListener("keydown", onEsc));
</script>

<template>
  <div v-if="open" class="mask agreement-mask" @click.self="onMaskClick">
    <div class="modal agreement-modal" role="dialog" aria-modal="true" :aria-labelledby="'agreement-title'">
      <header class="mhead">
        <div class="mhead-title">
          <b id="agreement-title">{{ t("agreement.title") }}</b>
          <span class="pill" :class="mandatory ? 'exp' : 'ok'">
            {{ mandatory ? t("agreement.badgeMandatory") : t("agreement.badgeReview") }}
          </span>
        </div>
        <button
          v-if="!mandatory"
          type="button"
          class="mclose"
          :disabled="submitting"
          @click="emit('close')"
        >
          <X :size="16" />
        </button>
      </header>

      <div class="content-pane agreement-body">
        <div class="card clause-card">
          <div class="clause-head">
            <ShieldCheck :size="15" class="clause-ico accent" />
            <span>{{ t("agreement.s1Title") }}</span>
          </div>
          <p class="clause-body">{{ t("agreement.s1Body") }}</p>
        </div>

        <div class="card clause-card">
          <div class="clause-head">
            <AlertTriangle :size="15" class="clause-ico warn" />
            <span>{{ t("agreement.s2Title") }}</span>
          </div>
          <p class="clause-body">{{ t("agreement.s2Body") }}</p>
        </div>

        <div class="card clause-card">
          <div class="clause-head">
            <AlertTriangle :size="15" class="clause-ico dim" />
            <span>{{ t("agreement.s3Title") }}</span>
          </div>
          <p class="clause-body">{{ t("agreement.s3Body") }}</p>
        </div>

        <div class="card clause-card">
          <div class="clause-head">
            <Trash2 :size="15" class="clause-ico ok" />
            <span>{{ t("agreement.s4Title") }}</span>
          </div>
          <p class="clause-body">{{ t("agreement.s4Body") }}</p>
        </div>
      </div>

      <footer class="mfoot agreement-foot">
        <template v-if="mandatory">
          <button
            type="button"
            class="ctrl-btn danger"
            :disabled="submitting"
            @click="emit('decline')"
          >
            <LogOut :size="14" />
            <span>{{ t("agreement.declineQuit") }}</span>
          </button>
          <button
            type="button"
            class="primary-btn"
            :disabled="submitting"
            @click="emit('accept')"
          >
            <Check :size="14" />
            <span>{{ t("agreement.acceptBtn") }}</span>
          </button>
        </template>
        <template v-else>
          <button type="button" class="primary-btn" @click="emit('close')">
            <span>{{ t("agreement.closeBtn") }}</span>
          </button>
        </template>
      </footer>
    </div>
  </div>
</template>

<style scoped>
.agreement-mask {
  z-index: 80;
}

.agreement-modal {
  width: 580px;
  height: auto;
  max-height: calc(100vh - 48px);
}

.agreement-body {
  gap: 10px;
  padding: 16px 20px 18px;
}

.clause-card {
  padding: 12px 15px;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.clause-head {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 13.5px;
  font-weight: 600;
  color: var(--tx);
}

.clause-ico {
  flex: none;
}
.clause-ico.accent {
  color: var(--acc-text);
}
.clause-ico.warn {
  color: var(--warn, #f0c272);
}
.clause-ico.dim {
  color: var(--dim);
}
.clause-ico.ok {
  color: var(--ok);
}

.clause-body {
  margin: 0;
  padding-left: 23px;
  font-size: 12.5px;
  line-height: 1.6;
  color: var(--dim);
}

.agreement-foot {
  justify-content: space-between;
}

.agreement-foot > :only-child {
  margin-left: auto;
}
</style>
