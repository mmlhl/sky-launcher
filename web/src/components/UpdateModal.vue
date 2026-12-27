<!-- @summary 版本更新弹窗：展示新版本变更日志、应用内下载进度、构建溯源风险提示与重启安装 -->
<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { AlertTriangle, Download, ExternalLink, Loader2, ShieldAlert, X } from "lucide-vue-next";
import {
  applyReleaseUpdate,
  cancelReleaseDownload,
  getReleaseDownloadStatus,
  openExternalUrl,
  startReleaseDownload,
  type ReleaseDownloadState,
  type ReleaseLatest,
  type VersionChangelog
} from "../api/client";
import { useI18n } from "../i18n";

const props = defineProps<{
  open: boolean;
  latest: ReleaseLatest | null;
  changelogs?: VersionChangelog[];
  currentVersion?: string;
  currentBuild?: number;
  allowDismiss?: boolean;
}>();

const emit = defineEmits<{
  close: [];
  dismiss: [build: number];
}>();

const { t } = useI18n();

const dlState = ref<ReleaseDownloadState>({
  status: "idle",
  downloaded: 0,
  total: 0,
  percent: 0,
  speed_bps: 0
});
const localError = ref("");
const applying = ref(false);
const cancelling = ref(false);

let pollTimer: number | null = null;
let autoApplyTimer: number | null = null;
let autoApplyTriggered = false;

const isForce = computed(() => Boolean(props.latest?.force));
const isDownloading = computed(() => dlState.value.status === "downloading");
const isVerifying = computed(() => dlState.value.status === "verifying");
const isBusyPhase = computed(
  () => isDownloading.value || isVerifying.value || applying.value || dlState.value.status === "applying"
);
const canClose = computed(() => !isForce.value && !applying.value && dlState.value.status !== "applying");
const showProgressArea = computed(
  () =>
    dlState.value.status !== "idle" &&
    !(dlState.value.status === "ready" && dlState.value.requires_confirm)
);
const canStartUpdate = computed(
  () =>
    Boolean(props.latest?.direct_url) &&
    (dlState.value.status === "idle" ||
      dlState.value.status === "cancelled" ||
      dlState.value.status === "error")
);
const canDismiss = computed(
  () =>
    Boolean(props.allowDismiss) &&
    !isForce.value &&
    dlState.value.status === "idle" &&
    !applying.value
);

const changelogEntries = computed<VersionChangelog[]>(() => {
  if (props.changelogs && props.changelogs.length > 0) {
    return props.changelogs;
  }
  if (props.latest?.changelog?.trim()) {
    return [
      {
        version: props.latest.version,
        build: props.latest.build,
        changelog: props.latest.changelog,
        published_at: props.latest.published_at
      }
    ];
  }
  return [];
});

function stopPolling() {
  if (pollTimer !== null) {
    window.clearInterval(pollTimer);
    pollTimer = null;
  }
}

function stopAutoApply() {
  if (autoApplyTimer !== null) {
    window.clearTimeout(autoApplyTimer);
    autoApplyTimer = null;
  }
}

function resetState() {
  stopPolling();
  stopAutoApply();
  autoApplyTriggered = false;
  applying.value = false;
  cancelling.value = false;
  localError.value = "";
  dlState.value = {
    status: "idle",
    downloaded: 0,
    total: 0,
    percent: 0,
    speed_bps: 0
  };
}

function formatBytes(bytes?: number): string {
  if (!bytes || bytes <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB"];
  let val = bytes;
  let idx = 0;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx++;
  }
  return `${val >= 100 || idx === 0 ? val.toFixed(0) : val.toFixed(1)} ${units[idx]}`;
}

function formatSpeed(bps?: number): string {
  if (!bps || bps <= 0) return "";
  if (bps >= 1024 * 1024) {
    return `${(bps / (1024 * 1024)).toFixed(1)} MB/s`;
  }
  return `${Math.max(1, Math.round(bps / 1024))} KB/s`;
}

async function triggerApply(forceUnverified: boolean) {
  if (applying.value) return;
  applying.value = true;
  localError.value = "";
  dlState.value = { ...dlState.value, status: "applying" };
  try {
    await applyReleaseUpdate(forceUnverified);
  } catch (err) {
    applying.value = false;
    localError.value = err instanceof Error ? err.message : String(err);
    dlState.value = { ...dlState.value, status: "error", error: localError.value };
  }
}

function handleDownloadState(next: ReleaseDownloadState) {
  dlState.value = next;
  if (next.status === "ready") {
    stopPolling();
    if (!next.requires_confirm && !autoApplyTriggered) {
      autoApplyTriggered = true;
      applying.value = true;
      stopAutoApply();
      autoApplyTimer = window.setTimeout(() => {
        void triggerApplyInternal(false);
      }, 500);
    }
  } else if (next.status === "error" || next.status === "cancelled" || next.status === "applying") {
    stopPolling();
    if (next.status === "error" && next.error) {
      localError.value = next.error;
    }
  }
}

async function triggerApplyInternal(forceUnverified: boolean) {
  localError.value = "";
  dlState.value = { ...dlState.value, status: "applying" };
  try {
    await applyReleaseUpdate(forceUnverified);
  } catch (err) {
    applying.value = false;
    autoApplyTriggered = false;
    localError.value = err instanceof Error ? err.message : String(err);
    dlState.value = { ...dlState.value, status: "error", error: localError.value };
  }
}

async function pollOnce() {
  try {
    const next = await getReleaseDownloadStatus();
    handleDownloadState(next);
  } catch (err) {
    stopPolling();
    localError.value = err instanceof Error ? err.message : String(err);
    dlState.value = { ...dlState.value, status: "error", error: localError.value };
  }
}

async function onStartDownload() {
  if (!props.latest || !props.latest.direct_url || isBusyPhase.value) return;
  localError.value = "";
  autoApplyTriggered = false;
  stopPolling();
  stopAutoApply();
  try {
    const initial = await startReleaseDownload(props.latest);
    handleDownloadState(initial);
    if (initial.status === "downloading" || initial.status === "verifying") {
      pollTimer = window.setInterval(() => {
        void pollOnce();
      }, 250);
    }
  } catch (err) {
    localError.value = err instanceof Error ? err.message : String(err);
    dlState.value = { ...dlState.value, status: "error", error: localError.value };
  }
}

async function onCancelDownload() {
  if (cancelling.value) return;
  cancelling.value = true;
  stopPolling();
  stopAutoApply();
  try {
    await cancelReleaseDownload();
    dlState.value = { ...dlState.value, status: "cancelled", speed_bps: 0 };
  } catch (err) {
    localError.value = err instanceof Error ? err.message : String(err);
  } finally {
    cancelling.value = false;
  }
}

async function onConfirmUnverified() {
  applying.value = false;
  await triggerApply(true);
}

function onCancelUnverified() {
  resetState();
}

async function onOpenGithub() {
  if (!props.latest?.download_url) return;
  try {
    await openExternalUrl(props.latest.download_url);
  } catch (err) {
    localError.value = err instanceof Error ? err.message : String(err);
  }
}

function onClose() {
  if (!canClose.value) return;
  if (isDownloading.value || isVerifying.value) {
    void onCancelDownload();
  }
  emit("close");
}

function onDismiss() {
  if (!props.latest || !canDismiss.value) return;
  emit("dismiss", props.latest.build);
}

function onEsc(e: KeyboardEvent) {
  if (props.open && canClose.value && e.key === "Escape") {
    onClose();
  }
}

watch(
  () => [props.open, props.latest?.build] as const,
  ([isOpen]) => {
    if (!isOpen) {
      resetState();
    } else {
      resetState();
    }
  }
);

onMounted(() => window.addEventListener("keydown", onEsc));
onUnmounted(() => {
  window.removeEventListener("keydown", onEsc);
  stopPolling();
  stopAutoApply();
});
</script>

<template>
  <div v-if="open && latest" class="mask update-mask" @click.self="onClose">
    <div class="modal update-modal" role="dialog" aria-modal="true" aria-labelledby="update-modal-title">
      <header class="mhead">
        <div class="mhead-title">
          <b id="update-modal-title">{{ t("update.title") }}</b>
          <span class="pill ok mono">v{{ latest.version }}</span>
          <span v-if="isForce" class="pill exp">{{ t("update.forceBadge") }}</span>
        </div>
        <button v-if="canClose" type="button" class="mclose" @click="onClose">
          <X :size="16" />
        </button>
      </header>

      <div class="content-pane update-body">
        <div class="card meta-card">
          <div class="meta-grid">
            <div class="meta-item">
              <span class="meta-label">{{ t("about.buildLabel") }}</span>
              <span class="meta-val mono">#{{ latest.build }}</span>
            </div>
            <div v-if="latest.size" class="meta-item">
              <span class="meta-label">{{ t("update.sizeLabel") }}</span>
              <span class="meta-val tabular">{{ formatBytes(latest.size) }}</span>
            </div>
            <div v-if="currentVersion" class="meta-item">
              <span class="meta-label">{{ t("update.currentLabel") }}</span>
              <span class="meta-val mono">
                v{{ currentVersion }}<template v-if="currentBuild"> (#{{ currentBuild }})</template>
              </span>
            </div>
          </div>
        </div>

        <div class="card-group">
          <h4 class="card-title">{{ t("update.changelogTitle") }}</h4>
          <div class="card changelog-card">
            <div v-if="changelogEntries.length === 0" class="changelog-empty">
              {{ t("update.noChangelog") }}
            </div>
            <div v-else class="changelog-list">
              <div v-for="entry in changelogEntries" :key="`${entry.version}-${entry.build}`" class="changelog-item">
                <div class="changelog-head">
                  <span class="mono changelog-ver">v{{ entry.version }}</span>
                  <span class="mono changelog-build">#{{ entry.build }}</span>
                  <span v-if="entry.published_at" class="changelog-date">{{ entry.published_at.slice(0, 10) }}</span>
                </div>
                <pre class="changelog-text">{{ entry.changelog }}</pre>
              </div>
            </div>
          </div>
        </div>

        <div v-if="dlState.status === 'ready' && dlState.requires_confirm" class="card risk-card">
          <div class="risk-head">
            <ShieldAlert :size="16" class="risk-ico" />
            <span>{{ t("update.unverifiedTitle") }}</span>
          </div>
          <p class="risk-desc">
            {{ dlState.warning || dlState.provenance?.summary || dlState.provenance?.detail }}
          </p>
          <div class="risk-actions">
            <button type="button" class="ctrl-btn" :disabled="applying" @click="onCancelUnverified">
              {{ t("actions.cancel") }}
            </button>
            <button type="button" class="ctrl-btn danger" :disabled="applying" @click="onConfirmUnverified">
              <AlertTriangle :size="13" />
              <span>{{ t("update.forceInstall") }}</span>
            </button>
          </div>
        </div>

        <div v-else-if="showProgressArea" class="card progress-card">
          <div class="progress-head">
            <span class="progress-status">
              <Loader2 v-if="isBusyPhase" :size="14" class="spin" />
              <span>
                <template v-if="dlState.status === 'applying' || applying">{{ t("update.applying") }}</template>
                <template v-else-if="dlState.status === 'verifying'">{{ t("update.verifying") }}</template>
                <template v-else-if="dlState.status === 'cancelled'">{{ t("update.cancelled") }}</template>
                <template v-else-if="dlState.status === 'error'">{{ localError || dlState.error }}</template>
                <template v-else>{{ t("update.downloading") }}</template>
              </span>
            </span>
            <span v-if="dlState.status === 'downloading' || dlState.status === 'verifying' || dlState.status === 'ready'" class="progress-pct mono tabular">
              {{ Math.round(dlState.percent) }}%
            </span>
          </div>

          <div
            v-if="dlState.status !== 'cancelled' && dlState.status !== 'error'"
            class="progress-track"
          >
            <div
              class="progress-fill"
              :style="{ width: `${Math.max(0, Math.min(100, dlState.percent))}%` }"
            />
          </div>

          <div v-if="dlState.status === 'downloading'" class="progress-meta tabular">
            <span>{{ formatBytes(dlState.downloaded) }} / {{ formatBytes(dlState.total) }}</span>
            <span v-if="dlState.speed_bps > 0">{{ formatSpeed(dlState.speed_bps) }}</span>
          </div>
        </div>
      </div>

      <footer class="mfoot update-foot">
        <div class="foot-left">
          <button v-if="canDismiss" type="button" class="ctrl-btn" @click="onDismiss">
            {{ t("update.dismissVersion") }}
          </button>
          <button
            v-if="latest.download_url"
            type="button"
            class="ctrl-btn"
            :disabled="applying || dlState.status === 'applying'"
            @click="onOpenGithub"
          >
            <ExternalLink :size="13" />
            <span>{{ t("update.githubDownload") }}</span>
          </button>
        </div>

        <div class="foot-right">
          <button
            v-if="isDownloading || isVerifying"
            type="button"
            class="ctrl-btn danger"
            :disabled="cancelling"
            @click="onCancelDownload"
          >
            {{ t("update.cancelDownload") }}
          </button>
          <button
            v-else-if="canClose && !(dlState.status === 'ready' && dlState.requires_confirm)"
            type="button"
            class="ctrl-btn"
            @click="onClose"
          >
            {{ t("update.closeBtn") }}
          </button>

          <button
            v-if="canStartUpdate"
            type="button"
            class="primary-btn"
            @click="onStartDownload"
          >
            <Download :size="14" />
            <span>{{ t("update.updateNow") }}</span>
          </button>
        </div>
      </footer>
    </div>
  </div>
</template>

<style scoped>
.update-mask {
  z-index: 75;
}

.update-modal {
  width: 560px;
  height: auto;
  max-height: calc(100vh - 48px);
}

.update-body {
  gap: 14px;
  padding: 16px 20px 18px;
}

.meta-card {
  padding: 12px 16px;
}

.meta-grid {
  display: flex;
  flex-wrap: wrap;
  gap: 16px 28px;
}

.meta-item {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.meta-label {
  font-size: 11.5px;
  color: var(--faint);
}

.meta-val {
  font-size: 13px;
  font-weight: 500;
  color: var(--tx);
}

.changelog-card {
  max-height: 220px;
  overflow-y: auto;
  padding: 12px 14px;
}

.changelog-empty {
  font-size: 12.5px;
  color: var(--dim);
}

.changelog-list {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.changelog-item + .changelog-item {
  padding-top: 12px;
  border-top: 1px solid var(--line);
}

.changelog-head {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 6px;
}

.changelog-ver {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--acc-text);
}

.changelog-build {
  font-size: 11.5px;
  color: var(--faint);
}

.changelog-date {
  margin-left: auto;
  font-size: 11.5px;
  color: var(--faint);
}

.changelog-text {
  margin: 0;
  white-space: pre-wrap;
  word-break: break-word;
  font-family: inherit;
  font-size: 12.5px;
  line-height: 1.55;
  color: var(--dim);
}

.progress-card {
  padding: 12px 14px;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.progress-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.progress-status {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  font-size: 12.5px;
  color: var(--tx);
}

.progress-pct {
  font-size: 12px;
  color: var(--acc-text);
}

.progress-track {
  height: 6px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.08);
  overflow: hidden;
}

.progress-fill {
  height: 100%;
  border-radius: 999px;
  background: linear-gradient(90deg, #c99f62 0%, #e5c38b 100%);
  transition: width 0.18s ease-out;
}

.progress-meta {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: 11.5px;
  color: var(--faint);
}

.risk-card {
  padding: 13px 15px;
  border-color: rgba(224, 141, 124, 0.42);
  background: rgba(224, 141, 124, 0.08);
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.risk-head {
  display: flex;
  align-items: center;
  gap: 7px;
  font-size: 13px;
  font-weight: 600;
  color: #f09e8f;
}

.risk-ico {
  flex: none;
}

.risk-desc {
  margin: 0;
  font-size: 12px;
  line-height: 1.55;
  color: var(--tx);
  word-break: break-word;
}

.risk-actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  margin-top: 2px;
}

.update-foot {
  justify-content: space-between;
  align-items: center;
  flex-wrap: wrap;
}

.foot-left,
.foot-right {
  display: flex;
  align-items: center;
  gap: 8px;
}

.spin {
  animation: spin 1s linear infinite;
}

@keyframes spin {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}
</style>
