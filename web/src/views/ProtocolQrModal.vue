<!-- @summary 应用内协议扫码登录弹窗（208x208 静区二维码、三步进度条、串行轮询与网页登录回退） -->
<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { AlertCircle, CheckCircle2, Globe, Loader2, QrCode, RefreshCw, Smartphone, X } from "lucide-vue-next";
import { cancelProtocolAuth, pollProtocolAuth, startProtocolAuth, type ProtocolAuthState } from "../api/client";
import { useI18n } from "../i18n";
import ChannelIcon from "../components/ChannelIcon.vue";

const props = defineProps<{
  show: boolean;
  channel: string;
  intent: "add" | "bind" | "login";
  accountId?: string;
}>();

const emit = defineEmits<{
  (e: "update:show", v: boolean): void;
  (e: "completed", res: ProtocolAuthState): void;
  (e: "fallback-web"): void;
}>();

const { t } = useI18n();

type ViewPhase = "loading" | "waiting" | "scanned" | "exchanging" | "confirmed" | "expired" | "failed";

const authState = ref<ProtocolAuthState | null>(null);
const localError = ref("");
const isLoading = ref(false);
const nowSec = ref(Math.floor(Date.now() / 1000));

let runId = 0;
let pollTimer: number | undefined;
let countdownTimer: number | undefined;
let confirmTimer: number | undefined;
let activeSessionId = "";
let sessionTerminal = false;
let pollInFlight = false;

const phase = computed<ViewPhase>(() => {
  if (isLoading.value && !authState.value) return "loading";
  const st = authState.value?.status;
  if (st === "waiting") return "waiting";
  if (st === "scanned") return "scanned";
  if (st === "exchanging") return "exchanging";
  if (st === "confirmed") return "confirmed";
  if (st === "expired") return "expired";
  if (st === "failed" || st === "canceled" || localError.value) return "failed";
  return "loading";
});

const currentStep = computed(() => {
  if (phase.value === "confirmed") return 3;
  if (phase.value === "scanned" || phase.value === "exchanging") return 2;
  return authState.value?.step && authState.value.step >= 1 ? authState.value.step : 1;
});

const remainingSeconds = computed(() => {
  const exp = authState.value?.expires_at;
  if (!exp) return null;
  return Math.max(0, exp - nowSec.value);
});

const titleText = computed(() => {
  if (props.intent === "bind") return t("protocolQr.titleBind", { channel: props.channel });
  if (props.intent === "login") return t("protocolQr.titleLogin", { channel: props.channel });
  return t("protocolQr.titleAdd", { channel: props.channel });
});

const errorText = computed(() => {
  if (localError.value) return localError.value;
  if (authState.value?.error_msg) return authState.value.error_msg;
  if (phase.value === "expired") return t("protocolQr.expired");
  return t("protocolQr.failed");
});

const steps = computed(() => [
  { num: 1, label: t("protocolQr.step1") },
  { num: 2, label: t("protocolQr.step2") },
  { num: 3, label: t("protocolQr.step3") }
]);

function clearTimers() {
  if (pollTimer !== undefined) {
    clearTimeout(pollTimer);
    pollTimer = undefined;
  }
  if (countdownTimer !== undefined) {
    clearInterval(countdownTimer);
    countdownTimer = undefined;
  }
  if (confirmTimer !== undefined) {
    clearTimeout(confirmTimer);
    confirmTimer = undefined;
  }
}

function cancelActiveSessionIfNeeded() {
  const sid = activeSessionId;
  if (!sid || sessionTerminal) return;
  activeSessionId = "";
  sessionTerminal = true;
  void cancelProtocolAuth(sid).catch(() => {});
}

function stopAndCleanup(cancelRemote: boolean) {
  runId += 1;
  pollInFlight = false;
  clearTimers();
  if (cancelRemote) {
    cancelActiveSessionIfNeeded();
  }
}

function ensureCountdownRunning() {
  if (countdownTimer !== undefined) return;
  nowSec.value = Math.floor(Date.now() / 1000);
  countdownTimer = window.setInterval(() => {
    nowSec.value = Math.floor(Date.now() / 1000);
  }, 1000);
}

function scheduleNextPoll(myRunId: number) {
  if (myRunId !== runId || !props.show || sessionTerminal) return;
  if (pollTimer !== undefined) clearTimeout(pollTimer);
  pollTimer = window.setTimeout(() => {
    void pollOnce(myRunId);
  }, 1000);
}

async function pollOnce(myRunId: number) {
  if (myRunId !== runId || !props.show || sessionTerminal || !activeSessionId || pollInFlight) return;
  pollInFlight = true;
  try {
    const res = await pollProtocolAuth(activeSessionId);
    if (myRunId !== runId || !props.show) return;
    authState.value = res;
    if (res.status === "confirmed") {
      sessionTerminal = true;
      clearTimers();
      confirmTimer = window.setTimeout(() => {
        if (myRunId !== runId || !props.show) return;
        emit("completed", res);
        emit("update:show", false);
      }, 700);
      return;
    }
    if (res.status === "expired" || res.status === "failed" || res.status === "canceled") {
      sessionTerminal = true;
      clearTimers();
      return;
    }
    scheduleNextPoll(myRunId);
  } catch (err) {
    if (myRunId !== runId || !props.show) return;
    sessionTerminal = true;
    clearTimers();
    localError.value = (err as Error).message || t("protocolQr.failed");
  } finally {
    pollInFlight = false;
  }
}

async function startSession() {
  stopAndCleanup(true);
  const myRunId = runId;
  authState.value = null;
  localError.value = "";
  activeSessionId = "";
  sessionTerminal = false;
  isLoading.value = true;

  try {
    const res = await startProtocolAuth({
      channel: props.channel,
      intent: props.intent,
      account_id: props.accountId
    });
    if (myRunId !== runId || !props.show) {
      if (res.session_id && res.status !== "confirmed") {
        void cancelProtocolAuth(res.session_id).catch(() => {});
      }
      return;
    }
    authState.value = res;
    activeSessionId = res.session_id;
    isLoading.value = false;
    ensureCountdownRunning();

    if (res.status === "confirmed") {
      sessionTerminal = true;
      confirmTimer = window.setTimeout(() => {
        if (myRunId !== runId || !props.show) return;
        emit("completed", res);
        emit("update:show", false);
      }, 700);
      return;
    }
    if (res.status === "expired" || res.status === "failed" || res.status === "canceled") {
      sessionTerminal = true;
      return;
    }
    scheduleNextPoll(myRunId);
  } catch (err) {
    if (myRunId !== runId || !props.show) return;
    isLoading.value = false;
    sessionTerminal = true;
    localError.value = (err as Error).message || t("protocolQr.failed");
  }
}

function handleCancel() {
  if (phase.value === "confirmed") return;
  stopAndCleanup(true);
  emit("update:show", false);
}

function handleFallbackWeb() {
  if (phase.value === "confirmed") return;
  stopAndCleanup(true);
  emit("update:show", false);
  emit("fallback-web");
}

function onEsc(e: KeyboardEvent) {
  if (props.show && phase.value !== "confirmed" && e.key === "Escape") {
    handleCancel();
  }
}

watch(
  () => props.show,
  (open) => {
    if (open) {
      void startSession();
    } else {
      stopAndCleanup(true);
      authState.value = null;
      localError.value = "";
      isLoading.value = false;
    }
  },
  { immediate: true }
);

onMounted(() => window.addEventListener("keydown", onEsc));
onUnmounted(() => {
  window.removeEventListener("keydown", onEsc);
  stopAndCleanup(true);
});
</script>

<template>
  <div v-if="show" class="mask" @click.self="handleCancel">
    <div class="modal compact qr-modal" role="dialog" aria-modal="true">
      <header class="mhead">
        <div class="mhead-title qr-mhead-title">
          <ChannelIcon :channel="channel" :size="16" tinted />
          <b>{{ titleText }}</b>
        </div>
        <button type="button" class="mclose" :disabled="phase === 'confirmed'" @click="handleCancel">
          <X :size="16" />
        </button>
      </header>

      <div class="content-pane qr-body">
        <!-- 3 步进度条 -->
        <div class="qr-steps" role="list">
          <template v-for="(st, idx) in steps" :key="st.num">
            <div v-if="idx > 0" class="qr-step-line" :class="{ active: currentStep >= st.num }" />
            <div
              class="qr-step"
              :class="{
                active: currentStep === st.num,
                done: currentStep > st.num || (phase === 'confirmed' && st.num === 3)
              }"
              role="listitem"
            >
              <span class="qr-step-num">{{ st.num }}</span>
              <span class="qr-step-lbl">{{ st.label }}</span>
            </div>
          </template>
        </div>

        <!-- 中央 208x208 留白静区二维码框 -->
        <div class="qr-stage">
          <div class="qr-box" :class="{ 'is-dimmed': phase === 'scanned', 'is-dark': phase !== 'waiting' && phase !== 'scanned' }">
            <template v-if="phase === 'waiting' || phase === 'scanned'">
              <img v-if="authState?.qr_data_url" :src="authState.qr_data_url" alt="QR Code" class="qr-img" />
              <div v-else class="qr-placeholder">
                <QrCode :size="64" />
              </div>
              <div v-if="phase === 'scanned'" class="qr-overlay">
                <div class="qr-scanned-badge">
                  <Smartphone :size="20" />
                  <span>{{ t("protocolQr.scannedTitle") }}</span>
                </div>
              </div>
            </template>

            <div v-else-if="phase === 'loading'" class="qr-state">
              <Loader2 :size="30" class="spin accent-ico" />
              <p>{{ t("protocolQr.generating") }}</p>
            </div>

            <div v-else-if="phase === 'exchanging'" class="qr-state">
              <Loader2 :size="30" class="spin accent-ico" />
              <p>{{ t("protocolQr.exchanging") }}</p>
            </div>

            <div v-else-if="phase === 'confirmed'" class="qr-state">
              <CheckCircle2 :size="36" class="ok-ico" />
              <p class="ok-txt">{{ t("protocolQr.confirmed") }}</p>
            </div>

            <div v-else class="qr-state">
              <AlertCircle :size="32" class="bad-ico" />
              <p class="bad-txt">{{ errorText }}</p>
              <button type="button" class="primary-btn qr-retry-btn" @click="startSession">
                <RefreshCw :size="13" />
                <span>{{ t("protocolQr.retry") }}</span>
              </button>
            </div>
          </div>

          <div class="qr-caption">
            <template v-if="phase === 'waiting'">
              <span class="qr-hint">{{ t("protocolQr.scanHint", { channel }) }}</span>
              <span v-if="remainingSeconds !== null" class="qr-timer tabular">
                {{ t("protocolQr.expiresIn", { sec: remainingSeconds }) }}
              </span>
            </template>
            <span v-else-if="phase === 'scanned'" class="qr-hint accent-txt">
              {{ t("protocolQr.scannedTitle") }}
            </span>
          </div>
        </div>
      </div>

      <footer class="mfoot qr-foot">
        <button
          type="button"
          class="ctrl-btn"
          :disabled="phase === 'confirmed'"
          @click="handleFallbackWeb"
        >
          <Globe :size="13" />
          <span>{{ t("protocolQr.fallbackWeb") }}</span>
        </button>
        <button
          type="button"
          class="ctrl-btn"
          :disabled="phase === 'confirmed'"
          @click="handleCancel"
        >
          {{ t("actions.cancel") }}
        </button>
      </footer>
    </div>
  </div>
</template>

<style scoped>
.qr-modal {
  width: 420px;
}

.qr-mhead-title {
  align-items: center;
  gap: 8px;
}

.qr-body {
  align-items: center;
  gap: 18px;
  padding-top: 18px;
  padding-bottom: 18px;
}

.qr-steps {
  width: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
}

.qr-step {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  color: var(--faint);
  font-size: 12px;
  white-space: nowrap;
  transition: color 0.16s ease-out;
}

.qr-step.active {
  color: var(--acc-text);
  font-weight: 600;
}

.qr-step.done {
  color: var(--ok);
  font-weight: 500;
}

.qr-step-num {
  width: 20px;
  height: 20px;
  display: grid;
  place-items: center;
  border-radius: 999px;
  border: 1px solid var(--line2);
  background: rgba(255, 255, 255, 0.03);
  font-size: 11px;
  font-variant-numeric: tabular-nums;
}

.qr-step.active .qr-step-num {
  border-color: rgba(216, 180, 124, 0.6);
  background: rgba(216, 180, 124, 0.18);
  color: var(--acc-text);
}

.qr-step.done .qr-step-num {
  border-color: color-mix(in srgb, var(--ok) 55%, transparent);
  background: var(--okbg);
  color: var(--ok);
}

.qr-step-line {
  width: 26px;
  height: 1px;
  background: var(--line2);
  transition: background-color 0.16s ease-out;
}

.qr-step-line.active {
  background: rgba(216, 180, 124, 0.55);
}

.qr-stage {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 10px;
}

.qr-box {
  position: relative;
  width: 208px;
  height: 208px;
  padding: 12px;
  border-radius: 14px;
  background: #ffffff;
  border: 1px solid rgba(255, 255, 255, 0.16);
  box-shadow: 0 12px 32px rgba(0, 0, 0, 0.38);
  display: grid;
  place-items: center;
  overflow: hidden;
}

.qr-box.is-dark {
  background: rgba(255, 255, 255, 0.035);
  border-color: var(--line2);
  box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.04);
}

.qr-img {
  width: 100%;
  height: 100%;
  display: block;
  object-fit: contain;
  border-radius: 6px;
  transition: opacity 0.2s ease-out, filter 0.2s ease-out;
}

.qr-box.is-dimmed .qr-img {
  opacity: 0.22;
  filter: blur(1.5px);
}

.qr-placeholder {
  color: #3a3d45;
  display: grid;
  place-items: center;
}

.qr-overlay {
  position: absolute;
  inset: 0;
  background: rgba(14, 15, 20, 0.72);
  backdrop-filter: blur(2px);
  display: grid;
  place-items: center;
  padding: 16px;
}

.qr-scanned-badge {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 8px;
  text-align: center;
  color: var(--tx);
  font-size: 12.5px;
  font-weight: 500;
  line-height: 1.45;
}

.qr-scanned-badge svg {
  color: var(--ok);
}

.qr-state {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 10px;
  padding: 12px;
  text-align: center;
}

.qr-state p {
  margin: 0;
  font-size: 12.5px;
  color: var(--dim);
  line-height: 1.45;
  word-break: break-word;
}

.qr-state p.ok-txt {
  color: var(--ok);
  font-weight: 600;
  font-size: 13.5px;
}

.qr-state p.bad-txt {
  color: var(--bad);
}

.accent-ico {
  color: var(--acc);
}

.ok-ico {
  color: var(--ok);
}

.bad-ico {
  color: var(--bad);
}

.qr-retry-btn {
  height: 30px;
  padding: 0 12px;
  font-size: 12px;
  margin-top: 2px;
}

.qr-caption {
  min-height: 36px;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 3px;
  text-align: center;
}

.qr-hint {
  font-size: 12.5px;
  color: var(--dim);
}

.qr-hint.accent-txt {
  color: var(--acc-text);
  font-weight: 500;
}

.qr-timer {
  font-size: 11.5px;
  color: var(--faint);
}

.qr-foot {
  justify-content: space-between;
}

.spin {
  animation: qrspin 1s linear infinite;
}

@keyframes qrspin {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}
</style>
