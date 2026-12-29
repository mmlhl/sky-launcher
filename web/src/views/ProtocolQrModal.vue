<!-- @summary 应用内协议登录弹窗（支持二维码扫码与 Steam 账密/令牌验证、三步进度条、串行轮询与网页登录回退） -->
<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import {
  AlertCircle,
  ArrowLeft,
  CheckCircle2,
  Eye,
  EyeOff,
  Globe,
  KeyRound,
  Loader2,
  QrCode,
  RefreshCw,
  ShieldCheck,
  Smartphone,
  X
} from "lucide-vue-next";
import {
  cancelProtocolAuth,
  pollProtocolAuth,
  startProtocolAuth,
  submitProtocolGuardCode,
  type ProtocolAuthState
} from "../api/client";
import { useI18n } from "../i18n";
import ChannelIcon from "../components/ChannelIcon.vue";

const props = withDefaults(
  defineProps<{
    show: boolean;
    channel: string;
    intent: "add" | "bind" | "login";
    accountId?: string;
    allowWebFallback?: boolean;
    supportsCredentials?: boolean;
  }>(),
  {
    allowWebFallback: true,
    supportsCredentials: false
  }
);

const emit = defineEmits<{
  (e: "update:show", v: boolean): void;
  (e: "completed", res: ProtocolAuthState): void;
  (e: "fallback-web"): void;
}>();

const { t } = useI18n();

type AuthMode = "qr" | "credentials";
type ViewPhase =
  | "loading"
  | "waiting"
  | "scanned"
  | "need_guard"
  | "exchanging"
  | "confirmed"
  | "expired"
  | "failed";

const activeMode = ref<AuthMode>("qr");
const authState = ref<ProtocolAuthState | null>(null);
const localError = ref("");
const isLoading = ref(false);
const nowSec = ref(Math.floor(Date.now() / 1000));

const accountName = ref("");
const password = ref("");
const showPassword = ref(false);
const guardCode = ref("");
const credSubmitting = ref(false);
const guardSubmitting = ref(false);
const credError = ref("");
const guardError = ref("");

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
  if (st === "need_guard") return "need_guard";
  if (st === "exchanging") return "exchanging";
  if (st === "confirmed") return "confirmed";
  if (st === "expired") return "expired";
  if (st === "failed" || st === "canceled" || localError.value) return "failed";
  return "loading";
});

const tabSwitchDisabled = computed(
  () => phase.value === "exchanging" || phase.value === "confirmed" || credSubmitting.value || guardSubmitting.value
);

const showUnifiedStatusStage = computed(() => {
  if (activeMode.value === "qr") return true;
  return (
    phase.value === "exchanging" ||
    phase.value === "confirmed" ||
    phase.value === "expired" ||
    phase.value === "failed"
  );
});

const currentStep = computed(() => {
  if (phase.value === "confirmed") return 3;
  if (activeMode.value === "credentials") {
    if (phase.value === "need_guard" || phase.value === "exchanging") return 2;
    return 1;
  }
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

const steps = computed(() => {
  if (activeMode.value === "credentials") {
    return [
      { num: 1, label: t("protocolQr.credStep1") },
      { num: 2, label: t("protocolQr.credStep2") },
      { num: 3, label: t("protocolQr.step3") }
    ];
  }
  return [
    { num: 1, label: t("protocolQr.step1") },
    { num: 2, label: t("protocolQr.step2") },
    { num: 3, label: t("protocolQr.step3") }
  ];
});

const guardHintText = computed(() => {
  const types = authState.value?.guard_types || [];
  const hint = authState.value?.guard_hint?.trim() || "";
  if (types.includes(2)) {
    return hint
      ? t("protocolQr.guardEmailHintWithAddr", { addr: hint })
      : t("protocolQr.guardEmailHint");
  }
  if (types.includes(4) && types.includes(3)) {
    return t("protocolQr.guardDeviceConfirmOrCode");
  }
  return t("protocolQr.guardDeviceCodeHint");
});

const hasDeviceConfirmPolling = computed(() => {
  const types = authState.value?.guard_types || [];
  return types.includes(4);
});

function clearSensitiveMemory() {
  password.value = "";
  showPassword.value = false;
}

function clearFormErrorsAndInputs(clearAccount = false) {
  clearSensitiveMemory();
  if (clearAccount) accountName.value = "";
  guardCode.value = "";
  credError.value = "";
  guardError.value = "";
  credSubmitting.value = false;
  guardSubmitting.value = false;
}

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

function completeWithSuccess(myRunId: number, res: ProtocolAuthState) {
  sessionTerminal = true;
  clearTimers();
  clearSensitiveMemory();
  guardCode.value = "";
  authState.value = res;
  confirmTimer = window.setTimeout(() => {
    if (myRunId !== runId || !props.show) return;
    emit("completed", res);
    emit("update:show", false);
  }, 700);
}

async function pollOnce(myRunId: number) {
  if (myRunId !== runId || !props.show || sessionTerminal || !activeSessionId || pollInFlight) return;
  pollInFlight = true;
  try {
    const res = await pollProtocolAuth(activeSessionId);
    if (myRunId !== runId || !props.show || sessionTerminal) return;
    authState.value = res;
    if (res.status === "confirmed") {
      completeWithSuccess(myRunId, res);
      return;
    }
    if (res.status === "expired" || res.status === "failed" || res.status === "canceled") {
      sessionTerminal = true;
      clearTimers();
      return;
    }
    scheduleNextPoll(myRunId);
  } catch (err) {
    if (myRunId !== runId || !props.show || sessionTerminal) return;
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
      account_id: props.accountId,
      mode: "qr"
    });
    if (myRunId !== runId || !props.show || activeMode.value !== "qr") {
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
      completeWithSuccess(myRunId, res);
      return;
    }
    if (res.status === "expired" || res.status === "failed" || res.status === "canceled") {
      sessionTerminal = true;
      return;
    }
    scheduleNextPoll(myRunId);
  } catch (err) {
    if (myRunId !== runId || !props.show || activeMode.value !== "qr") return;
    isLoading.value = false;
    sessionTerminal = true;
    localError.value = (err as Error).message || t("protocolQr.failed");
  }
}

async function submitCredentials() {
  if (credSubmitting.value || activeMode.value !== "credentials") return;
  const user = accountName.value.trim();
  const pwd = password.value;
  if (!user || !pwd) {
    credError.value = t("protocolQr.credRequired");
    return;
  }

  stopAndCleanup(true);
  const myRunId = runId;
  authState.value = null;
  localError.value = "";
  credError.value = "";
  guardError.value = "";
  guardCode.value = "";
  activeSessionId = "";
  sessionTerminal = false;
  credSubmitting.value = true;

  try {
    const res = await startProtocolAuth({
      channel: props.channel,
      intent: props.intent,
      account_id: props.accountId,
      mode: "credentials",
      account_name: user,
      password: pwd
    });
    if (myRunId !== runId || !props.show || activeMode.value !== "credentials") {
      clearSensitiveMemory();
      if (res.session_id && res.status !== "confirmed") {
        void cancelProtocolAuth(res.session_id).catch(() => {});
      }
      return;
    }

    credSubmitting.value = false;

    if (res.status === "failed" || res.status === "canceled") {
      sessionTerminal = true;
      authState.value = null;
      credError.value = res.error_msg || t("protocolQr.failed");
      return;
    }

    // 账密校验进入下一步后立即清除内存中的明文密码
    clearSensitiveMemory();
    authState.value = res;
    activeSessionId = res.session_id;
    ensureCountdownRunning();

    if (res.status === "confirmed") {
      completeWithSuccess(myRunId, res);
      return;
    }
    if (res.status === "expired") {
      sessionTerminal = true;
      return;
    }
    if (res.status === "need_guard" || res.status === "exchanging") {
      scheduleNextPoll(myRunId);
    }
  } catch (err) {
    if (myRunId !== runId || !props.show || activeMode.value !== "credentials") return;
    credSubmitting.value = false;
    sessionTerminal = true;
    authState.value = null;
    credError.value = (err as Error).message || t("protocolQr.failed");
  }
}

async function submitGuard() {
  if (guardSubmitting.value || !activeSessionId || sessionTerminal) return;
  const code = guardCode.value.trim();
  if (!code) {
    guardError.value = t("protocolQr.guardCodeRequired");
    return;
  }

  const myRunId = runId;
  guardError.value = "";
  guardSubmitting.value = true;

  try {
    const res = await submitProtocolGuardCode({
      session_id: activeSessionId,
      code
    });
    if (myRunId !== runId || !props.show || sessionTerminal) return;
    guardSubmitting.value = false;

    if (res.status === "confirmed") {
      completeWithSuccess(myRunId, res);
      return;
    }
    if (res.status === "exchanging") {
      authState.value = res;
      scheduleNextPoll(myRunId);
      return;
    }
    if (res.status === "need_guard") {
      authState.value = res;
      if (res.error_msg) {
        guardError.value = res.error_msg;
      }
      scheduleNextPoll(myRunId);
      return;
    }
    if (res.status === "expired" || res.status === "canceled") {
      sessionTerminal = true;
      clearTimers();
      authState.value = res;
      return;
    }
    if (res.status === "failed") {
      guardError.value = res.error_msg || t("protocolQr.guardFailed");
    }
  } catch (err) {
    if (myRunId !== runId || !props.show || sessionTerminal) return;
    guardSubmitting.value = false;
    guardError.value = (err as Error).message || t("protocolQr.guardFailed");
  }
}

function resetCredentialsToForm() {
  stopAndCleanup(true);
  authState.value = null;
  localError.value = "";
  isLoading.value = false;
  clearFormErrorsAndInputs(false);
}

function switchMode(mode: AuthMode) {
  if (mode === activeMode.value || tabSwitchDisabled.value) return;
  clearFormErrorsAndInputs(false);
  activeMode.value = mode;
  if (mode === "qr") {
    void startSession();
  } else {
    stopAndCleanup(true);
    authState.value = null;
    localError.value = "";
    isLoading.value = false;
  }
}

function handleRetry() {
  if (activeMode.value === "credentials") {
    resetCredentialsToForm();
  } else {
    void startSession();
  }
}

function handleCancel() {
  if (phase.value === "confirmed") return;
  stopAndCleanup(true);
  clearFormErrorsAndInputs(true);
  emit("update:show", false);
}

function handleFallbackWeb() {
  if (!props.allowWebFallback || phase.value === "confirmed") return;
  stopAndCleanup(true);
  clearFormErrorsAndInputs(true);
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
      activeMode.value = "qr";
      clearFormErrorsAndInputs(true);
      void startSession();
    } else {
      stopAndCleanup(true);
      clearFormErrorsAndInputs(true);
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
  clearFormErrorsAndInputs(true);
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

      <!-- 可选扫码 / 账密分段标签栏 -->
      <div v-if="supportsCredentials" class="mode-bar">
        <div class="mode-tabs" role="tablist">
          <button
            type="button"
            role="tab"
            class="mode-tab"
            :class="{ active: activeMode === 'qr' }"
            :aria-selected="activeMode === 'qr'"
            :disabled="tabSwitchDisabled"
            @click="switchMode('qr')"
          >
            <QrCode :size="14" />
            <span>{{ t("protocolQr.tabQr") }}</span>
          </button>
          <button
            type="button"
            role="tab"
            class="mode-tab"
            :class="{ active: activeMode === 'credentials' }"
            :aria-selected="activeMode === 'credentials'"
            :disabled="tabSwitchDisabled"
            @click="switchMode('credentials')"
          >
            <KeyRound :size="14" />
            <span>{{ t("protocolQr.tabCredentials") }}</span>
          </button>
        </div>
      </div>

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

        <!-- 统一状态舞台：QR 模式全程或账密模式的 exchanging/confirmed/expired/failed -->
        <div v-if="showUnifiedStatusStage" class="qr-stage">
          <div
            class="qr-box"
            :class="{
              'is-dimmed': phase === 'scanned',
              'is-dark': phase !== 'waiting' && phase !== 'scanned'
            }"
          >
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
              <button type="button" class="primary-btn qr-retry-btn" @click="handleRetry">
                <RefreshCw :size="13" />
                <span>{{ activeMode === "credentials" ? t("protocolQr.credRetry") : t("protocolQr.retry") }}</span>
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

        <!-- Steam Guard 令牌验证子视图 -->
        <form v-else-if="phase === 'need_guard'" class="cred-form" @submit.prevent="submitGuard">
          <div class="guard-card">
            <div class="guard-head">
              <ShieldCheck :size="18" class="accent-ico" />
              <span>{{ t("protocolQr.guardTitle") }}</span>
              <span v-if="remainingSeconds !== null" class="guard-timer tabular">
                {{ t("protocolQr.expiresIn", { sec: remainingSeconds }) }}
              </span>
            </div>
            <p class="guard-hint">{{ guardHintText }}</p>
            <p v-if="hasDeviceConfirmPolling" class="guard-polling">
              <Loader2 :size="12" class="spin" />
              <span>{{ t("protocolQr.guardPollingHint") }}</span>
            </p>
          </div>

          <label class="cred-field">
            <span class="cred-lbl">{{ t("protocolQr.guardCodeLabel") }}</span>
            <input
              v-model="guardCode"
              type="text"
              class="ctrl-inp guard-code-inp"
              autocomplete="one-time-code"
              autocapitalize="characters"
              spellcheck="false"
              maxlength="12"
              :placeholder="t('protocolQr.guardCodePlaceholder')"
              :disabled="guardSubmitting"
              autofocus
            />
          </label>

          <p v-if="guardError" class="cred-error">
            <AlertCircle :size="14" />
            <span>{{ guardError }}</span>
          </p>

          <div class="guard-actions">
            <button
              type="button"
              class="ctrl-btn"
              :disabled="guardSubmitting"
              @click="resetCredentialsToForm"
            >
              <ArrowLeft :size="13" />
              <span>{{ t("protocolQr.guardBack") }}</span>
            </button>
            <button
              type="submit"
              class="primary-btn cred-submit-btn"
              :disabled="guardSubmitting || !guardCode.trim()"
            >
              <Loader2 v-if="guardSubmitting" :size="14" class="spin" />
              <span>{{ guardSubmitting ? t("protocolQr.guardSubmitting") : t("protocolQr.guardSubmit") }}</span>
            </button>
          </div>
        </form>

        <!-- 账密登录暗色表单 -->
        <form v-else class="cred-form" @submit.prevent="submitCredentials">
          <label class="cred-field">
            <span class="cred-lbl">{{ t("protocolQr.accountLabel") }}</span>
            <input
              v-model="accountName"
              type="text"
              class="ctrl-inp"
              autocomplete="username"
              spellcheck="false"
              :placeholder="t('protocolQr.accountPlaceholder')"
              :disabled="credSubmitting"
              autofocus
            />
          </label>

          <label class="cred-field">
            <span class="cred-lbl">{{ t("protocolQr.passwordLabel") }}</span>
            <div class="pwd-wrap">
              <input
                v-model="password"
                :type="showPassword ? 'text' : 'password'"
                class="ctrl-inp pwd-inp"
                autocomplete="current-password"
                :placeholder="t('protocolQr.passwordPlaceholder')"
                :disabled="credSubmitting"
              />
              <button
                type="button"
                class="pwd-eye"
                :title="showPassword ? t('protocolQr.hidePassword') : t('protocolQr.showPassword')"
                :aria-label="showPassword ? t('protocolQr.hidePassword') : t('protocolQr.showPassword')"
                :disabled="credSubmitting"
                @click="showPassword = !showPassword"
              >
                <EyeOff v-if="showPassword" :size="15" />
                <Eye v-else :size="15" />
              </button>
            </div>
          </label>

          <p class="cred-privacy">{{ t("protocolQr.credPrivacyHint") }}</p>

          <p v-if="credError" class="cred-error">
            <AlertCircle :size="14" />
            <span>{{ credError }}</span>
          </p>

          <button
            type="submit"
            class="primary-btn cred-login-btn"
            :disabled="credSubmitting || !accountName.trim() || !password"
          >
            <Loader2 v-if="credSubmitting" :size="14" class="spin" />
            <span>{{ credSubmitting ? t("protocolQr.credSubmitting") : t("protocolQr.credSubmit") }}</span>
          </button>
        </form>
      </div>

      <footer class="mfoot qr-foot" :class="{ 'no-fallback': !props.allowWebFallback }">
        <button
          v-if="props.allowWebFallback"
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

.mode-bar {
  padding: 12px 22px 0;
  flex: none;
}

.mode-tabs {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 4px;
  padding: 3px;
  border-radius: 10px;
  border: 1px solid var(--line);
  background: rgba(255, 255, 255, 0.025);
}

.mode-tab {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  height: 30px;
  padding: 0 10px;
  border: 1px solid transparent;
  border-radius: 7px;
  background: transparent;
  color: var(--dim);
  font-family: inherit;
  font-size: 12.5px;
  font-weight: 500;
  cursor: pointer;
  transition: background-color 0.15s ease-out, color 0.15s ease-out, border-color 0.15s ease-out;
}

.mode-tab:hover:not(:disabled) {
  color: var(--tx);
}

.mode-tab.active {
  background: rgba(216, 180, 124, 0.16);
  border-color: rgba(216, 180, 124, 0.34);
  color: var(--acc-text);
  font-weight: 600;
}

.mode-tab:disabled {
  opacity: 0.45;
  cursor: default;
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
  width: 248px;
  min-height: 208px;
  height: auto;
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
  max-height: 112px;
  overflow-y: auto;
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

.cred-form {
  width: 100%;
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.cred-field {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.cred-lbl {
  font-size: 12px;
  color: var(--dim);
}

.pwd-wrap {
  position: relative;
  display: flex;
  align-items: center;
}

.pwd-inp {
  padding-right: 36px;
}

.pwd-eye {
  position: absolute;
  right: 4px;
  width: 28px;
  height: 28px;
  display: grid;
  place-items: center;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--faint);
  cursor: pointer;
  transition: color 0.14s ease-out, background-color 0.14s ease-out;
}

.pwd-eye:hover:not(:disabled) {
  color: var(--tx);
  background: rgba(255, 255, 255, 0.06);
}

.pwd-eye:disabled {
  opacity: 0.45;
  cursor: default;
}

.cred-privacy {
  margin: 0;
  padding: 9px 11px;
  border-radius: 9px;
  border: 1px solid var(--line);
  background: rgba(255, 255, 255, 0.024);
  font-size: 11.5px;
  color: var(--dim);
  line-height: 1.5;
}

.cred-error {
  margin: 0;
  display: flex;
  align-items: flex-start;
  gap: 6px;
  padding: 8px 10px;
  border-radius: 8px;
  border: 1px solid rgba(224, 141, 124, 0.28);
  background: var(--badbg);
  color: var(--bad);
  font-size: 12px;
  line-height: 1.45;
  word-break: break-word;
}

.cred-error svg {
  flex: none;
  margin-top: 2px;
}

.cred-login-btn {
  width: 100%;
  height: 36px;
  margin-top: 2px;
}

.guard-card {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 11px 13px;
  border-radius: 10px;
  border: 1px solid rgba(216, 180, 124, 0.24);
  background: rgba(216, 180, 124, 0.07);
}

.guard-head {
  display: flex;
  align-items: center;
  gap: 7px;
  font-size: 13px;
  font-weight: 600;
  color: var(--tx);
}

.guard-timer {
  margin-left: auto;
  font-size: 11.5px;
  font-weight: 500;
  color: var(--faint);
}

.guard-hint {
  margin: 0;
  font-size: 12px;
  color: var(--dim);
  line-height: 1.45;
}

.guard-polling {
  margin: 0;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 11.5px;
  color: var(--acc-text);
}

.guard-code-inp {
  text-transform: uppercase;
  letter-spacing: 0.14em;
  font-family: Consolas, "Cascadia Mono", monospace;
  font-size: 14px;
  font-weight: 600;
  text-align: center;
}

.guard-actions {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  margin-top: 2px;
}

.cred-submit-btn {
  flex: 1;
}

.qr-foot {
  justify-content: space-between;
}

.qr-foot.no-fallback {
  justify-content: flex-end;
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
