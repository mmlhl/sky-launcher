<!-- @summary 1:1 复刻国服 SettingsPanel 居中毛玻璃双栏设置弹层（游戏与多开 / 数据与诊断） -->
<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import {
  AlertTriangle,
  ArrowRightLeft,
  Check,
  Compass,
  Copy,
  Cpu,
  Database,
  Download,
  ExternalLink,
  FileText,
  FolderOpen,
  Gamepad2,
  HardDrive,
  Info,
  Monitor,
  RefreshCw,
  RotateCcw,
  Search,
  Shield,
  ShieldCheck,
  SlidersHorizontal,
  Trash2,
  Upload,
  X
} from "lucide-vue-next";
import AppLogo from "../components/AppLogo.vue";
import {
  createLauncherShortcut,
  exportBackup,
  factoryReset,
  getInstallStatus,
  getProvenance,
  getStorageStats,
  importBackup,
  openExternalUrl,
  releaseCheck,
  updateInstallMode,
  type AppConfig,
  type InstallMode,
  type InstallNewerAction,
  type InstallOlderAction,
  type InstallStatusView,
  type ProvenanceView,
  type ReleaseLatest,
  type StorageStats,
  type VersionChangelog
} from "../api/client";
import { useI18n, type LocaleCode } from "../i18n";
import { useToast } from "../composables/useToast";

const props = defineProps<{
  show: boolean;
  config: AppConfig | null;
  busy: boolean;
  initialTab?: "general" | "data" | "about";
}>();

const emit = defineEmits<{
  (e: "update:show", v: boolean): void;
  (e: "save-patch", patch: Partial<AppConfig>): void;
  (e: "detect"): void;
  (e: "pick-folder", field: "game_dir" | "mirror_root"): void;
  (e: "open-logs"): void;
  (e: "clear-cache"): void;
  (e: "change-locale", loc: LocaleCode): void;
  (e: "data-changed"): void;
  (e: "open-agreement"): void;
  (e: "open-update", payload: { latest: ReleaseLatest; changelogs: VersionChangelog[] }): void;
  (e: "install-status-changed", status: InstallStatusView): void;
}>();

const { locale, t, supportedLocales } = useI18n();
const toast = useToast();
const activeTab = ref<"general" | "data" | "about">("general");
const confirmClear = ref(false);
const confirmReset = ref(false);
const confirmCleanManaged = ref(false);
const pendingClearRefresh = ref(false);
const storageStats = ref<StorageStats | null>(null);
const storageLoading = ref(false);
const installStatus = ref<InstallStatusView | null>(null);
const installLoading = ref(false);
const installSaving = ref(false);
const migrating = ref(false);
const provenanceView = ref<ProvenanceView | null>(null);
const provenanceLoading = ref(false);
const checkingUpdate = ref(false);
const copiedSha = ref(false);
let copiedShaTimer: number | undefined;
const exporting = ref(false);
const importing = ref(false);
const creatingShortcut = ref(false);
const resetting = ref(false);
const minWDraft = ref(320);
const minHDraft = ref(180);
const mouseMinDraft = ref(3);
const idleCpuDraft = ref(0);
const idleTrimDraft = ref(0);

// 打开弹层或配置刷新时同步小窗最小尺寸与守护节能参数草稿
watch(
  () =>
    [
      props.show,
      props.config?.small_window_min_w,
      props.config?.small_window_min_h,
      props.config?.mouse_arbiter_min,
      props.config?.idle_cpu_cap,
      props.config?.idle_trim_sec
    ] as const,
  ([, minW, minH, mouseMin, cpuCap, trimSec]) => {
    minWDraft.value = minW && minW > 0 ? minW : 320;
    minHDraft.value = minH && minH > 0 ? minH : 180;
    mouseMinDraft.value = mouseMin && mouseMin > 0 ? clampInt(mouseMin, 1, 60, 3) : 3;
    idleCpuDraft.value = cpuCap && cpuCap > 0 ? clampInt(cpuCap, 15, 100, 35) : 0;
    idleTrimDraft.value = trimSec && trimSec > 0 ? clampInt(trimSec, 30, 600, 120) : 0;
  },
  { immediate: true }
);

function normalizeDefaultLayoutMode(mode?: string): "tile" | "focus" | "cascade" | "fullscreen" {
  const m = (mode || "").trim().toLowerCase();
  if (m === "fullscreen") return "fullscreen";
  if (m === "focus" || m === "master" || m === "auto" || m === "lshape") return "focus";
  if (m === "cascade" || m.startsWith("cascade:")) return "cascade";
  return "tile";
}

function clampInt(val: number, min: number, max: number, fallback: number): number {
  if (!Number.isFinite(val)) return fallback;
  return Math.max(min, Math.min(max, Math.round(val)));
}

function commitMinSize() {
  const w = clampInt(minWDraft.value, 120, 1024, 320);
  const h = clampInt(minHDraft.value, 68, 720, 180);
  minWDraft.value = w;
  minHDraft.value = h;
  emit("save-patch", { small_window_min_w: w, small_window_min_h: h });
}

const mouseGuardMode = computed<"login" | "always" | "off">(() => {
  if (!props.config?.mouse_arbiter) return "off";
  return (props.config?.mouse_arbiter_min ?? 3) < 0 ? "always" : "login";
});

const mouseGuardDesc = computed(() => {
  if (mouseGuardMode.value === "off") return t("settings.mouseGuardDescOff");
  if (mouseGuardMode.value === "always") return t("settings.mouseGuardDescAlways");
  return t("settings.mouseGuardDescLogin", { min: mouseMinDraft.value });
});

function selectMouseGuardMode(mode: "login" | "always" | "off") {
  if (mode === "off") {
    emit("save-patch", { mouse_arbiter: false });
    return;
  }
  if (mode === "always") {
    emit("save-patch", { mouse_arbiter: true, mouse_arbiter_min: -1 });
    return;
  }
  const mins = clampInt(mouseMinDraft.value, 1, 60, 3);
  mouseMinDraft.value = mins;
  emit("save-patch", { mouse_arbiter: true, mouse_arbiter_min: mins });
}

function commitMouseArbiterMin() {
  const mins = clampInt(mouseMinDraft.value, 1, 60, 3);
  mouseMinDraft.value = mins;
  emit("save-patch", { mouse_arbiter: true, mouse_arbiter_min: mins });
}

function commitIdlePowerParams() {
  const rawCpu = Number(idleCpuDraft.value);
  const cpu = !Number.isFinite(rawCpu) || rawCpu <= 0 ? 0 : clampInt(rawCpu, 15, 100, 35);
  const rawTrim = Number(idleTrimDraft.value);
  const trim = !Number.isFinite(rawTrim) || rawTrim <= 0 ? 0 : clampInt(rawTrim, 30, 600, 120);
  idleCpuDraft.value = cpu;
  idleTrimDraft.value = trim;
  emit("save-patch", { idle_cpu_cap: cpu, idle_trim_sec: trim });
}

function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return "0 B";
  if (bytes < 1024) return `${Math.round(bytes)} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GB`;
}

async function loadStorageStats() {
  if (storageLoading.value) return;
  storageLoading.value = true;
  try {
    storageStats.value = await getStorageStats();
  } catch (err) {
    toast.error((err as Error).message);
  } finally {
    storageLoading.value = false;
  }
}

async function loadInstallStatus() {
  if (installLoading.value) return;
  installLoading.value = true;
  try {
    const status = await getInstallStatus();
    installStatus.value = status;
    emit("install-status-changed", status);
  } catch (err) {
    toast.error((err as Error).message);
  } finally {
    installLoading.value = false;
  }
}

async function loadProvenance(refresh = false) {
  if (provenanceLoading.value) return;
  provenanceLoading.value = true;
  try {
    provenanceView.value = await getProvenance(refresh);
  } catch (err) {
    toast.error((err as Error).message);
  } finally {
    provenanceLoading.value = false;
  }
}

watch(
  () => props.show,
  (show) => {
    if (show && props.initialTab) {
      activeTab.value = props.initialTab;
    }
  }
);

watch(
  () => [props.show, activeTab.value] as const,
  ([show, tab]) => {
    if (show && tab === "data") {
      void loadStorageStats();
      void loadInstallStatus();
    } else if (show && tab === "about") {
      void loadProvenance(false);
    }
  },
  { immediate: true }
);

async function onCheckUpdate() {
  if (checkingUpdate.value) return;
  checkingUpdate.value = true;
  try {
    const res = await releaseCheck(props.config?.app_build || 0);
    if (res.has_update && res.latest) {
      toast.info(t("about.hasUpdateToast", { version: res.latest.version, build: res.latest.build }));
      close();
      emit("open-update", {
        latest: res.latest,
        changelogs: res.changelogs || []
      });
    } else {
      toast.success(t("about.upToDate"));
    }
  } catch (err) {
    const errMsg = (err as Error).message || String(err);
    const prefix = t("about.checkFailed", { error: errMsg, msg: errMsg, message: errMsg, reason: errMsg });
    toast.error(prefix.includes(errMsg) ? prefix : `${prefix}: ${errMsg}`);
  } finally {
    checkingUpdate.value = false;
  }
}

async function copySha256(sha: string) {
  if (!sha) return;
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(sha);
    } else {
      const ta = document.createElement("textarea");
      ta.value = sha;
      ta.style.position = "fixed";
      ta.style.opacity = "0";
      document.body.appendChild(ta);
      ta.select();
      document.execCommand("copy");
      document.body.removeChild(ta);
    }
    copiedSha.value = true;
    if (copiedShaTimer !== undefined) window.clearTimeout(copiedShaTimer);
    copiedShaTimer = window.setTimeout(() => {
      copiedSha.value = false;
      copiedShaTimer = undefined;
    }, 1800);
  } catch (err) {
    toast.error((err as Error).message);
  }
}

async function onOpenExternal(url: string) {
  if (!url) return;
  try {
    await openExternalUrl(url);
  } catch (err) {
    toast.error((err as Error).message);
  }
}

watch(
  () => props.busy,
  (isBusy) => {
    if (!isBusy && pendingClearRefresh.value) {
      pendingClearRefresh.value = false;
      void loadStorageStats();
    }
  }
);

function onConfirmClearCache() {
  confirmClear.value = false;
  pendingClearRefresh.value = true;
  emit("clear-cache");
}

async function onExportBackup() {
  if (exporting.value || importing.value) return;
  exporting.value = true;
  try {
    const res = await exportBackup();
    if (res.cancelled) {
      toast.info(t("backup.cancelled"));
      return;
    }
    toast.success(
      t("backup.exportOk", {
        accounts: res.accounts,
        groups: res.groups,
        tokens: res.tokens,
        profiles: res.profiles,
        path: res.path || ""
      })
    );
  } catch (err) {
    toast.error((err as Error).message);
  } finally {
    exporting.value = false;
  }
}

async function onImportBackup() {
  if (exporting.value || importing.value) return;
  importing.value = true;
  try {
    const res = await importBackup();
    if (res.cancelled) {
      toast.info(t("backup.cancelled"));
      return;
    }
    toast.success(
      t("backup.importOk", {
        accounts: res.accounts,
        groups: res.groups,
        tokens: res.tokens,
        profiles: res.profiles,
        path: res.path || ""
      })
    );
    emit("data-changed");
    void loadStorageStats();
  } catch (err) {
    toast.error((err as Error).message);
  } finally {
    importing.value = false;
  }
}

async function onCreateLauncherShortcut() {
  if (creatingShortcut.value) return;
  creatingShortcut.value = true;
  const wasStale = Boolean(installStatus.value?.launcher_shortcut_stale);
  try {
    const res = await createLauncherShortcut();
    toast.success(
      wasStale ? t("install.shortcutUpdatedOk") : t("shortcut.createdOk", { name: res.name, path: res.path })
    );
    void loadInstallStatus();
  } catch (err) {
    toast.error((err as Error).message);
  } finally {
    creatingShortcut.value = false;
  }
}

async function onSelectInstallMode(mode: InstallMode) {
  if (installSaving.value || migrating.value) return;
  if (installStatus.value?.install_mode === mode) return;
  installSaving.value = true;
  confirmCleanManaged.value = false;
  try {
    const next = await updateInstallMode({ mode });
    installStatus.value = next;
    emit("install-status-changed", next);
    toast.success(t("install.modeSavedOk"));
  } catch (err) {
    toast.error((err as Error).message);
  } finally {
    installSaving.value = false;
  }
}

async function onMigrateToManaged() {
  if (installSaving.value || migrating.value) return;
  migrating.value = true;
  confirmCleanManaged.value = false;
  try {
    const next = await updateInstallMode({
      mode: "managed",
      migrate_now: true,
      launch_migrated: true,
      update_shortcut: Boolean(installStatus.value?.launcher_shortcut_exists)
    });
    installStatus.value = next;
    emit("install-status-changed", next);
    toast.success(t("install.migrateRestartToast"));
  } catch (err) {
    toast.error((err as Error).message);
  } finally {
    migrating.value = false;
  }
}

async function onCleanManagedCopy() {
  if (installSaving.value || migrating.value) return;
  installSaving.value = true;
  try {
    const next = await updateInstallMode({ clean_managed: true });
    installStatus.value = next;
    confirmCleanManaged.value = false;
    emit("install-status-changed", next);
    toast.success(t("install.cleanManagedOk"));
  } catch (err) {
    toast.error((err as Error).message);
  } finally {
    installSaving.value = false;
  }
}

async function onChangeNewerAction(action: InstallNewerAction) {
  if (installSaving.value || migrating.value) return;
  installSaving.value = true;
  try {
    const next = await updateInstallMode({ newer_action: action });
    installStatus.value = next;
    emit("install-status-changed", next);
    toast.success(t("install.modeSavedOk"));
  } catch (err) {
    toast.error((err as Error).message);
  } finally {
    installSaving.value = false;
  }
}

async function onChangeOlderAction(action: InstallOlderAction) {
  if (installSaving.value || migrating.value) return;
  installSaving.value = true;
  try {
    const next = await updateInstallMode({ older_action: action });
    installStatus.value = next;
    emit("install-status-changed", next);
    toast.success(t("install.modeSavedOk"));
  } catch (err) {
    toast.error((err as Error).message);
  } finally {
    installSaving.value = false;
  }
}

async function onFactoryReset() {
  if (resetting.value) return;
  resetting.value = true;
  try {
    await factoryReset();
    confirmReset.value = false;
    toast.success(t("reset.doneOk"));
    emit("data-changed");
    close();
  } catch (err) {
    toast.error((err as Error).message);
  } finally {
    resetting.value = false;
  }
}

function close() {
  confirmClear.value = false;
  confirmReset.value = false;
  confirmCleanManaged.value = false;
  emit("update:show", false);
}

function onEsc(e: KeyboardEvent) {
  if (props.show && e.key === "Escape") close();
}

onMounted(() => window.addEventListener("keydown", onEsc));
onUnmounted(() => {
  window.removeEventListener("keydown", onEsc);
  if (copiedShaTimer !== undefined) window.clearTimeout(copiedShaTimer);
});

const displayVersion = computed(() => {
  const raw = provenanceView.value?.version || props.config?.app_version || "0.1.0";
  return raw.replace(/^v/i, "");
});

const isDevBuild = computed(() =>
  Boolean(provenanceView.value?.is_dev_build ?? props.config?.is_dev_build)
);

const displayBuild = computed(() => {
  const num = provenanceView.value?.build ?? props.config?.app_build ?? 0;
  const raw = provenanceView.value?.build_raw || props.config?.app_build_raw || "";
  if (num > 0) return `#${num}`;
  return raw && raw !== "0" ? raw : t("about.devBadge");
});

const displayBuildTime = computed(
  () => provenanceView.value?.build_time || props.config?.app_build_time || "—"
);

const displayGoVersion = computed(() => provenanceView.value?.go_version || "—");

const provenanceStatus = computed(
  () => provenanceView.value?.provenance?.status || (isDevBuild.value ? "dev" : "unverified")
);

const provenanceBadgeClass = computed(() => {
  switch (provenanceStatus.value) {
    case "verified":
      return "prov-verified";
    case "dev":
      return "prov-dev";
    case "disabled":
      return "prov-disabled";
    case "mismatch":
      return "prov-mismatch";
    default:
      return "prov-unverified";
  }
});

const provenanceStatusLabel = computed(() => {
  switch (provenanceStatus.value) {
    case "verified":
      return t("about.statusVerified");
    case "dev":
      return t("about.statusDev");
    case "disabled":
      return t("about.statusDisabled");
    case "mismatch":
      return t("about.statusMismatch");
    default:
      return t("about.statusUnverified");
  }
});

const provSha256 = computed(() => provenanceView.value?.provenance?.sha256 || "");

const shortSha256 = computed(() => {
  const sha = provSha256.value;
  if (!sha) return "—";
  if (sha.length <= 24) return sha;
  return `${sha.slice(0, 12)}…${sha.slice(-10)}`;
});

const provCommitSha = computed(() => provenanceView.value?.provenance?.commit_sha || "");

const shortCommitSha = computed(() => {
  const sha = provCommitSha.value;
  if (!sha) return "—";
  return sha.slice(0, 10);
});

const trustedRepo = computed(() =>
  (
    provenanceView.value?.provenance?.repo ||
    provenanceView.value?.trusted_repo ||
    props.config?.trusted_repo ||
    ""
  ).trim()
);

const githubRepoUrl = computed(() => {
  const repo = (provenanceView.value?.trusted_repo || props.config?.trusted_repo || "").trim();
  return repo ? `https://github.com/${repo}` : "";
});

const githubReleasesUrl = computed(() => {
  const url = (provenanceView.value?.github_url || props.config?.github_url || "").trim();
  if (url) return url;
  return githubRepoUrl.value ? `${githubRepoUrl.value}/releases` : "";
});

const steamStateText = computed(() => {
  if (!props.config?.steam_running) return t("steam.statusStopped");
  if (!props.config?.steam_logged_in) return t("steam.statusRunningNoUser");
  return t("steam.statusLoggedIn");
});

const steamModeDesc = computed(() => {
  const m = props.config?.steam_mode || "auto";
  if (m === "native") return t("settings.steamModeNative");
  if (m === "stub") return t("settings.steamModeStub");
  return t("settings.steamModeAuto");
});

const installEffectiveMode = computed<"managed" | "portable">(() =>
  installStatus.value?.install_mode === "portable" ? "portable" : "managed"
);

const installBadgeClass = computed(() => {
  const st = installStatus.value;
  if (!st) return "";
  if (st.is_dev_build) return "prov-dev";
  if (st.is_managed) return "prov-verified";
  if (st.install_mode === "portable") return "ok";
  return "prov-unverified";
});

const installBadgeLabel = computed(() => {
  const st = installStatus.value;
  if (!st) return "";
  if (st.is_dev_build) return t("install.badgeDev");
  if (st.is_managed) return t("install.badgeManaged");
  if (st.install_mode === "portable") return t("install.badgePortable");
  return t("install.badgeExternalManaged");
});

const installModeDesc = computed(() => {
  const st = installStatus.value;
  if (!st) return "";
  if (st.is_dev_build) return t("install.descDev");
  if (st.install_mode === "portable") {
    return st.is_managed ? t("install.descPortableInsideManaged") : t("install.descPortableActive");
  }
  return st.is_managed ? t("install.descManagedActive") : t("install.descManagedPending");
});

const showMigrateAction = computed(() => {
  const st = installStatus.value;
  if (!st || st.is_dev_build || st.is_managed) return false;
  return installEffectiveMode.value === "managed" || st.in_volatile_dir;
});

const showCleanManagedAction = computed(() => {
  const st = installStatus.value;
  if (!st) return false;
  return st.install_mode === "portable" && !st.is_managed && st.managed_exists;
});

const showConflictPolicies = computed(() => installEffectiveMode.value !== "portable");

const shortcutDesc = computed(() => {
  const st = installStatus.value;
  if (!st) return "";
  if (st.launcher_shortcut_exists && st.launcher_shortcut_stale) {
    return t("install.shortcutDescStale", { target: st.launcher_shortcut_target || "—" });
  }
  if (st.launcher_shortcut_exists) {
    return t("install.shortcutDescValid", {
      target: st.launcher_shortcut_target || st.expected_shortcut_target || "—"
    });
  }
  return t("install.shortcutDescMissing", {
    target: st.expected_shortcut_target || st.current_exe || "—"
  });
});

const shortcutBtnLabel = computed(() => {
  const st = installStatus.value;
  if (!st || !st.launcher_shortcut_exists) return t("install.shortcutCreateBtn");
  return st.launcher_shortcut_stale ? t("install.shortcutUpdateBtn") : t("install.shortcutRecreateBtn");
});
</script>

<template>
  <div v-if="show" class="mask" @click.self="close">
    <div class="modal" role="dialog" aria-modal="true">
      <header class="mhead">
        <div class="mhead-title">
          <b>{{ t("nav.settings") }}</b>
          <span class="mhead-sub">{{ t("settings.subtitle") }}</span>
        </div>
        <button type="button" class="mclose" @click="close"><X :size="16" /></button>
      </header>

      <div class="body">
        <nav class="nav-rail">
          <button type="button" class="nav-item" :class="{ active: activeTab === 'general' }" @click="activeTab = 'general'">
            <SlidersHorizontal :size="15" /><span>{{ t("settings.tabGame") }}</span>
          </button>
          <button type="button" class="nav-item" :class="{ active: activeTab === 'data' }" @click="activeTab = 'data'">
            <HardDrive :size="15" /><span>{{ t("settings.tabData") }}</span>
          </button>
          <button type="button" class="nav-item" :class="{ active: activeTab === 'about' }" @click="activeTab = 'about'">
            <ShieldCheck :size="15" /><span>{{ t("about.tab") }}</span>
          </button>
        </nav>

        <main class="content-pane">
          <template v-if="activeTab === 'general'">
            <section class="card-group">
              <h3 class="card-title"><Gamepad2 :size="13" /><span>{{ t("settings.gameGroup") }}</span></h3>
              <div class="card">
                <div class="srow srow-wrap">
                  <div class="srow-meta">
                    <div class="srow-title">
                      <span>{{ t("settings.gameDir") }}</span>
                      <span class="pill" :class="config?.game_valid ? 'ok' : 'exp'">
                        {{ config?.game_valid ? t("overview.gameValid") : t("steam.statusStopped") }}
                      </span>
                    </div>
                    <div class="srow-desc">
                      <span class="mono-pill ellipsis" :title="config?.game_dir">{{ config?.game_dir || "—" }}</span>
                    </div>
                  </div>
                  <div class="srow-ctrl">
                    <button type="button" class="ctrl-btn" :disabled="busy" @click="emit('pick-folder', 'game_dir')">
                      <FolderOpen :size="13" /><span>{{ t("settings.browse") }}</span>
                    </button>
                    <button type="button" class="ctrl-btn" :disabled="busy" @click="emit('detect')">
                      <Search :size="13" /><span>{{ t("settings.autoDetect") }}</span>
                    </button>
                  </div>
                </div>

                <div class="srow srow-wrap">
                  <div class="srow-meta">
                    <div class="srow-title">{{ t("settings.mirrorRoot") }}</div>
                    <div class="srow-desc">{{ t("settings.mirrorRootDesc") }}</div>
                    <div class="srow-desc">
                      <span class="mono-pill ellipsis" :title="config?.mirror_root">{{ config?.mirror_root || "—" }}</span>
                    </div>
                  </div>
                  <div class="srow-ctrl">
                    <button type="button" class="ctrl-btn" :disabled="busy" @click="emit('pick-folder', 'mirror_root')">
                      <FolderOpen :size="13" /><span>{{ t("settings.browse") }}</span>
                    </button>
                  </div>
                </div>
                <div v-if="config && !config.same_drive_ok" class="warn-banner">
                  <AlertTriangle :size="14" /><span>{{ t("settings.sameDriveWarn") }}</span>
                </div>
              </div>
            </section>

            <section class="card-group">
              <h3 class="card-title"><Cpu :size="13" /><span>{{ t("settings.strategyGroup") }}</span></h3>
              <div class="card">
                <div class="srow srow-wrap">
                  <div class="srow-meta">
                    <div class="srow-title">{{ t("settings.steamModeLabel") }}</div>
                    <div class="srow-desc">{{ steamModeDesc }}</div>
                  </div>
                  <div class="srow-ctrl">
                    <div class="segs">
                      <button type="button" :class="{ on: config?.steam_mode === 'auto' }" @click="emit('save-patch', { steam_mode: 'auto' })">
                        {{ t("settings.steamModeAutoShort") }}
                      </button>
                      <button type="button" :class="{ on: config?.steam_mode === 'native' }" @click="emit('save-patch', { steam_mode: 'native' })">
                        {{ t("settings.steamModeNativeShort") }}
                      </button>
                      <button type="button" :class="{ on: config?.steam_mode === 'stub' }" @click="emit('save-patch', { steam_mode: 'stub' })">
                        {{ t("settings.steamModeStubShort") }}
                      </button>
                    </div>
                  </div>
                </div>

                <div class="srow srow-wrap">
                  <div class="srow-meta">
                    <div class="srow-title">{{ t("settings.steamGameLang") }}</div>
                    <div class="srow-desc">
                      {{ config?.steam_mode === "native" ? t("settings.steamGameLangNativeHint") : t("settings.steamGameLangDesc") }}
                    </div>
                  </div>
                  <div class="srow-ctrl">
                    <select
                      class="ctrl-sel"
                      :disabled="config?.steam_mode === 'native'"
                      :value="config?.steam_game_lang || ''"
                      @change="(e) => emit('save-patch', { steam_game_lang: (e.target as HTMLSelectElement).value })"
                    >
                      <option value="">{{ t("settings.steamGameLangAuto") }}</option>
                      <option value="schinese">简体中文</option>
                      <option value="tchinese">繁體中文</option>
                      <option value="english">English</option>
                      <option value="japanese">日本語</option>
                      <option value="koreana">한국어</option>
                      <option value="french">Français</option>
                      <option value="german">Deutsch</option>
                      <option value="spanish">Español</option>
                      <option value="latam">Español (Latinoamérica)</option>
                      <option value="portuguese">Português</option>
                      <option value="brazilian">Português (Brasil)</option>
                      <option value="russian">Русский</option>
                      <option value="italian">Italiano</option>
                      <option value="indonesian">Bahasa Indonesia</option>
                      <option value="vietnamese">Tiếng Việt</option>
                      <option value="thai">ไทย</option>
                    </select>
                  </div>
                </div>

                <div class="srow">
                  <div class="srow-meta">
                    <div class="srow-title">{{ t("prefs.autoEnter") }}</div>
                  </div>
                  <input
                    type="checkbox"
                    class="switch"
                    :checked="Boolean(config?.auto_enter)"
                    @change="(e) => emit('save-patch', { auto_enter: (e.target as HTMLInputElement).checked })"
                  />
                </div>

                <div class="srow">
                  <div class="srow-meta">
                    <div class="srow-title">{{ t("settings.autoFailover") }}</div>
                    <div class="srow-desc">{{ t("settings.autoFailoverDesc") }}</div>
                  </div>
                  <input
                    type="checkbox"
                    class="switch"
                    :checked="Boolean(config?.auto_failover)"
                    @change="(e) => emit('save-patch', { auto_failover: (e.target as HTMLInputElement).checked })"
                  />
                </div>

                <div class="srow srow-wrap">
                  <div class="srow-meta">
                    <div class="srow-title">{{ t("accounts.prefsSummary") }}</div>
                  </div>
                  <div class="srow-ctrl pref-fields">
                    <label class="pref-field">
                      <span>{{ t("prefs.displayMode") }}</span>
                      <select
                        class="ctrl-sel"
                        :value="config?.default_display_mode || ''"
                        @change="(e) => emit('save-patch', { default_display_mode: (e.target as HTMLSelectElement).value })"
                      >
                        <option value="">{{ t("prefs.displayFollow") }}</option>
                        <option value="window">{{ t("prefs.displayWindow") }}</option>
                        <option value="fullscreen">{{ t("prefs.displayFullscreen") }}</option>
                      </select>
                    </label>
                    <label class="pref-field">
                      <span>{{ t("prefs.qualityMode") }}</span>
                      <select
                        class="ctrl-sel"
                        :value="config?.default_quality_mode || ''"
                        @change="(e) => emit('save-patch', { default_quality_mode: (e.target as HTMLSelectElement).value })"
                      >
                        <option value="">{{ t("prefs.qualityFollow") }}</option>
                        <option value="LowPower">{{ t("prefs.qualityLowPower") }}</option>
                        <option value="Default">{{ t("prefs.qualityDefault") }}</option>
                        <option value="HighQuality">{{ t("prefs.qualityHigh") }}</option>
                        <option value="Presentation">{{ t("prefs.qualityPresentation") }}</option>
                      </select>
                    </label>
                    <label class="pref-field">
                      <span>{{ t("prefs.fpsLabel") }}</span>
                      <select
                        class="ctrl-sel"
                        :value="config?.default_quality_fps || 0"
                        @change="(e) => emit('save-patch', { default_quality_fps: Number((e.target as HTMLSelectElement).value) })"
                      >
                        <option :value="0">{{ t("prefs.qualityFollow") }}</option>
                        <option :value="30">30 FPS</option>
                        <option :value="60">60 FPS</option>
                        <option :value="120">120 FPS</option>
                      </select>
                    </label>
                  </div>
                </div>

                <div class="srow srow-wrap">
                  <div class="srow-meta">
                    <div class="srow-title">{{ t("settings.defaultLayoutMode") }}</div>
                    <div class="srow-desc">{{ t("settings.defaultLayoutModeDesc") }}</div>
                  </div>
                  <div class="srow-ctrl">
                    <select
                      class="ctrl-sel"
                      :value="normalizeDefaultLayoutMode(config?.default_layout_mode)"
                      @change="(e) => emit('save-patch', { default_layout_mode: (e.target as HTMLSelectElement).value })"
                    >
                      <option value="tile">{{ t("layoutModes.tile") }}</option>
                      <option value="focus">{{ t("layoutModes.focus") }}</option>
                      <option value="cascade">{{ t("layoutModes.cascade") }}</option>
                      <option value="fullscreen">{{ t("layoutModes.fullscreen") }}</option>
                    </select>
                  </div>
                </div>

                <div class="srow">
                  <div class="srow-meta">
                    <div class="srow-title">{{ t("settings.smallWindow") }}</div>
                    <div class="srow-desc">{{ t("settings.smallWindowDesc") }}</div>
                  </div>
                  <input
                    type="checkbox"
                    class="switch"
                    :checked="Boolean(config?.small_window)"
                    @change="(e) => emit('save-patch', { small_window: (e.target as HTMLInputElement).checked })"
                  />
                </div>

                <div v-if="config?.small_window" class="srow srow-wrap">
                  <div class="srow-meta">
                    <div class="srow-title">{{ t("settings.smallWindowMinW") }} × {{ t("settings.smallWindowMinH") }}</div>
                  </div>
                  <div class="srow-ctrl">
                    <label class="dim-field">
                      <span>{{ t("settings.smallWindowMinW") }}</span>
                      <input
                        v-model.number="minWDraft"
                        type="number"
                        class="ctrl-inp dim-inp"
                        min="120"
                        max="1024"
                        placeholder="320"
                        @change="commitMinSize"
                        @keyup.enter="commitMinSize"
                      />
                    </label>
                    <span class="dim-sep">×</span>
                    <label class="dim-field">
                      <span>{{ t("settings.smallWindowMinH") }}</span>
                      <input
                        v-model.number="minHDraft"
                        type="number"
                        class="ctrl-inp dim-inp"
                        min="68"
                        max="720"
                        placeholder="180"
                        @change="commitMinSize"
                        @keyup.enter="commitMinSize"
                      />
                    </label>
                  </div>
                </div>

                <div class="srow srow-wrap">
                  <div class="srow-meta">
                    <div class="srow-title">{{ t("settings.mouseArbiter") }}</div>
                    <div class="srow-desc">{{ mouseGuardDesc }}</div>
                  </div>
                  <div class="srow-ctrl">
                    <div class="segs">
                      <button type="button" :class="{ on: mouseGuardMode === 'login' }" @click="selectMouseGuardMode('login')">
                        {{ t("settings.mouseGuardModeLogin") }}
                      </button>
                      <button type="button" :class="{ on: mouseGuardMode === 'always' }" @click="selectMouseGuardMode('always')">
                        {{ t("settings.mouseGuardModeAlways") }}
                      </button>
                      <button type="button" :class="{ on: mouseGuardMode === 'off' }" @click="selectMouseGuardMode('off')">
                        {{ t("settings.mouseGuardModeOff") }}
                      </button>
                    </div>
                  </div>
                </div>

                <div v-if="mouseGuardMode === 'login'" class="srow srow-wrap">
                  <div class="srow-meta">
                    <div class="srow-title">{{ t("settings.mouseArbiterMin") }}</div>
                    <div class="srow-desc">{{ t("settings.mouseArbiterMinDesc") }}</div>
                  </div>
                  <div class="srow-ctrl">
                    <label class="dim-field">
                      <span>{{ t("settings.mouseGuardFallbackPrefix") }}</span>
                      <input
                        v-model.number="mouseMinDraft"
                        type="number"
                        class="ctrl-inp dim-inp"
                        min="1"
                        max="60"
                        @change="commitMouseArbiterMin"
                        @keyup.enter="commitMouseArbiterMin"
                      />
                      <span>{{ t("settings.mouseArbiterMinUnit") }}</span>
                    </label>
                  </div>
                </div>

                <div class="srow">
                  <div class="srow-meta">
                    <div class="srow-title">{{ t("settings.idlePowerSave") }}</div>
                    <div class="srow-desc">{{ t("settings.idlePowerSaveDesc") }}</div>
                  </div>
                  <input
                    type="checkbox"
                    class="switch"
                    :checked="Boolean(config?.idle_power_save)"
                    @change="(e) => emit('save-patch', { idle_power_save: (e.target as HTMLInputElement).checked })"
                  />
                </div>

                <div v-if="config?.idle_power_save" class="srow srow-wrap">
                  <div class="srow-meta">
                    <div class="srow-title">{{ t("settings.idleCpuCap") }} · {{ t("settings.idleTrimSec") }}</div>
                    <div class="srow-desc">{{ t("settings.idleCpuCapHint") }} · {{ t("settings.idleTrimSecHint") }}</div>
                  </div>
                  <div class="srow-ctrl">
                    <label class="dim-field">
                      <span>{{ t("settings.idleCpuCap") }}</span>
                      <input
                        v-model.number="idleCpuDraft"
                        type="number"
                        class="ctrl-inp dim-inp"
                        min="0"
                        max="100"
                        placeholder="0"
                        @change="commitIdlePowerParams"
                        @keyup.enter="commitIdlePowerParams"
                      />
                      <span>%</span>
                    </label>
                    <label class="dim-field">
                      <span>{{ t("settings.idleTrimSec") }}</span>
                      <input
                        v-model.number="idleTrimDraft"
                        type="number"
                        class="ctrl-inp dim-inp"
                        min="0"
                        max="600"
                        step="30"
                        placeholder="0"
                        @change="commitIdlePowerParams"
                        @keyup.enter="commitIdlePowerParams"
                      />
                      <span>s</span>
                    </label>
                  </div>
                </div>

                <div class="srow">
                  <div class="srow-meta"><div class="srow-title">{{ t("app.language") }}</div></div>
                  <!-- 语言列表由 i18n 注册表驱动：少量语言用分段按钮，语言增多后自动切换为下拉框 -->
                  <div v-if="supportedLocales.length <= 3" class="segs">
                    <button
                      v-for="opt in supportedLocales"
                      :key="opt.value"
                      type="button"
                      :class="{ on: locale === opt.value }"
                      @click="emit('change-locale', opt.value)"
                    >
                      {{ opt.label }}
                    </button>
                  </div>
                  <div v-else class="srow-ctrl">
                    <select
                      class="ctrl-sel"
                      :value="locale"
                      @change="(e) => emit('change-locale', (e.target as HTMLSelectElement).value)"
                    >
                      <option v-for="opt in supportedLocales" :key="opt.value" :value="opt.value">{{ opt.label }}</option>
                    </select>
                  </div>
                </div>

                <div class="srow srow-wrap">
                  <div class="srow-meta">
                    <div class="srow-title">{{ t("settings.oauthProxy") }}</div>
                    <div class="srow-desc">{{ t("settings.oauthProxyMoved") }}</div>
                  </div>
                  <span v-if="config?.oauth_proxy" class="mono-pill ellipsis">{{ config.oauth_proxy }}</span>
                </div>
              </div>
            </section>
          </template>

          <template v-else-if="activeTab === 'data'">
            <section class="card-group">
              <h3 class="card-title"><Compass :size="13" /><span>{{ t("install.sectionTitle") }}</span></h3>
              <div class="card">
                <div class="srow srow-wrap">
                  <div class="srow-meta">
                    <div class="srow-title">
                      <span>{{ t("install.modeTitle") }}</span>
                      <span v-if="installStatus" class="pill" :class="installBadgeClass">{{ installBadgeLabel }}</span>
                    </div>
                    <div v-if="installStatus" class="srow-desc">{{ installModeDesc }}</div>
                  </div>
                  <div class="srow-ctrl">
                    <div class="segs">
                      <button
                        type="button"
                        :disabled="busy || installSaving || migrating || !installStatus"
                        :class="{ on: installEffectiveMode === 'managed' }"
                        @click="onSelectInstallMode('managed')"
                      >
                        {{ t("install.modeManaged") }}
                      </button>
                      <button
                        type="button"
                        :disabled="busy || installSaving || migrating || !installStatus"
                        :class="{ on: installEffectiveMode === 'portable' }"
                        @click="onSelectInstallMode('portable')"
                      >
                        {{ t("install.modePortable") }}
                      </button>
                    </div>
                  </div>
                </div>

                <div v-if="installStatus?.current_exe" class="srow srow-wrap">
                  <div class="srow-meta">
                    <div class="srow-title">{{ t("install.currentExeLabel") }}</div>
                    <div class="srow-desc">
                      <span class="mono-pill ellipsis" :title="installStatus.current_exe">{{ installStatus.current_exe }}</span>
                    </div>
                    <template v-if="installStatus.managed_exists && !installStatus.is_managed && installStatus.managed_path">
                      <div class="srow-desc install-subpath">
                        <span>{{ t("install.managedPathLabel") }}:</span>
                        <span class="mono-pill ellipsis" :title="installStatus.managed_path">{{ installStatus.managed_path }}</span>
                      </div>
                    </template>
                  </div>
                  <div v-if="showMigrateAction || showCleanManagedAction" class="srow-ctrl">
                    <button
                      v-if="showMigrateAction"
                      type="button"
                      class="primary-btn"
                      :disabled="busy || installSaving || migrating"
                      @click="onMigrateToManaged"
                    >
                      <ArrowRightLeft :size="13" />
                      <span>{{ migrating ? t("install.migrating") : t("install.migrateAndRestart") }}</span>
                    </button>
                    <template v-if="showCleanManagedAction">
                      <template v-if="confirmCleanManaged">
                        <button type="button" class="ctrl-btn" :disabled="installSaving" @click="confirmCleanManaged = false">
                          {{ t("actions.cancel") }}
                        </button>
                        <button type="button" class="ctrl-btn danger" :disabled="busy || installSaving" @click="onCleanManagedCopy">
                          {{ t("actions.confirm") }}
                        </button>
                      </template>
                      <button
                        v-else
                        type="button"
                        class="ctrl-btn danger"
                        :disabled="busy || installSaving"
                        @click="confirmCleanManaged = true"
                      >
                        <Trash2 :size="13" />
                        <span>{{ t("install.cleanManagedBtn") }}</span>
                      </button>
                    </template>
                  </div>
                </div>
                <div v-if="confirmCleanManaged" class="warn-banner">
                  <AlertTriangle :size="14" /><span>{{ t("install.cleanManagedConfirm") }}</span>
                </div>

                <template v-if="installStatus && showConflictPolicies">
                  <div class="srow srow-wrap">
                    <div class="srow-meta">
                      <div class="srow-title">{{ t("install.conflictNewerTitle") }}</div>
                      <div class="srow-desc">{{ t("install.conflictNewerDesc") }}</div>
                    </div>
                    <div class="srow-ctrl">
                      <select
                        class="ctrl-sel"
                        :disabled="busy || installSaving || migrating"
                        :value="installStatus.newer_action || ''"
                        @change="(e) => onChangeNewerAction((e.target as HTMLSelectElement).value as InstallNewerAction)"
                      >
                        <option value="">{{ t("install.conflictAsk") }}</option>
                        <option value="auto_replace">{{ t("install.conflictAutoReplace") }}</option>
                      </select>
                    </div>
                  </div>
                  <div class="srow srow-wrap">
                    <div class="srow-meta">
                      <div class="srow-title">{{ t("install.conflictOlderTitle") }}</div>
                      <div class="srow-desc">{{ t("install.conflictOlderDesc") }}</div>
                    </div>
                    <div class="srow-ctrl">
                      <select
                        class="ctrl-sel"
                        :disabled="busy || installSaving || migrating"
                        :value="installStatus.older_action || ''"
                        @change="(e) => onChangeOlderAction((e.target as HTMLSelectElement).value as InstallOlderAction)"
                      >
                        <option value="">{{ t("install.conflictAsk") }}</option>
                        <option value="launch_managed">{{ t("install.conflictLaunchManaged") }}</option>
                      </select>
                    </div>
                  </div>
                </template>

                <div class="srow srow-wrap">
                  <div class="srow-meta">
                    <div class="srow-title">
                      <span>{{ t("install.shortcutTitle") }}</span>
                      <span
                        v-if="installStatus?.launcher_shortcut_exists"
                        class="pill"
                        :class="installStatus.launcher_shortcut_stale ? 'prov-unverified' : 'ok'"
                      >
                        {{ installStatus.launcher_shortcut_stale ? t("install.shortcutStale") : t("install.shortcutCreated") }}
                      </span>
                    </div>
                    <div class="srow-desc">{{ shortcutDesc }}</div>
                  </div>
                  <div class="srow-ctrl">
                    <button
                      type="button"
                      :class="installStatus?.launcher_shortcut_stale ? 'primary-btn' : 'ctrl-btn'"
                      :disabled="busy || creatingShortcut"
                      @click="onCreateLauncherShortcut"
                    >
                      <ExternalLink :size="13" /><span>{{ shortcutBtnLabel }}</span>
                    </button>
                  </div>
                </div>
              </div>
            </section>

            <section class="card-group">
              <div class="card-head-row">
                <h3 class="card-title"><Database :size="13" /><span>{{ t("storage.sectionTitle") }}</span></h3>
                <button type="button" class="ctrl-btn sm-btn" :disabled="storageLoading" @click="loadStorageStats">
                  <RefreshCw :size="12" :class="{ spin: storageLoading }" /><span>{{ t("storage.refreshBtn") }}</span>
                </button>
              </div>
              <div class="card">
                <div v-if="storageLoading && !storageStats" class="srow">
                  <div class="srow-desc">{{ t("storage.loading") }}</div>
                </div>
                <template v-else-if="storageStats">
                  <div class="srow">
                    <div class="srow-meta">
                      <div class="srow-title">{{ t("storage.mirrorLabel") }}</div>
                      <div class="srow-desc">{{ t("storage.mirrorCount", { count: storageStats.mirror_count, n: storageStats.mirror_count }) }}</div>
                    </div>
                    <span class="mono-pill">{{ formatBytes(storageStats.mirror_bytes) }}</span>
                  </div>
                  <div class="srow">
                    <div class="srow-meta"><div class="srow-title">{{ t("storage.profilesLabel") }}</div></div>
                    <span class="mono-pill">{{ formatBytes(storageStats.profiles_bytes) }}</span>
                  </div>
                  <div class="srow">
                    <div class="srow-meta"><div class="srow-title">{{ t("storage.cacheLabel") }}</div></div>
                    <span class="mono-pill">{{ formatBytes(storageStats.cache_bytes) }}</span>
                  </div>
                  <div class="srow">
                    <div class="srow-meta"><div class="srow-title">{{ t("storage.totalLabel") }}</div></div>
                    <span class="mono-pill total-pill">{{ formatBytes(storageStats.total_bytes) }}</span>
                  </div>
                </template>
              </div>
            </section>

            <section class="card-group">
              <h3 class="card-title"><HardDrive :size="13" /><span>{{ t("backup.sectionTitle") }}</span></h3>
              <div class="card">
                <div class="srow srow-wrap">
                  <div class="srow-meta">
                    <div class="srow-title">{{ t("backup.cardTitle") }}</div>
                    <div class="srow-desc">{{ t("backup.desc") }}</div>
                  </div>
                  <div class="srow-ctrl">
                    <button type="button" class="ctrl-btn" :disabled="busy || exporting || importing" @click="onExportBackup">
                      <Download :size="13" /><span>{{ exporting ? t("backup.exporting") : t("backup.exportBtn") }}</span>
                    </button>
                    <button type="button" class="ctrl-btn" :disabled="busy || exporting || importing" @click="onImportBackup">
                      <Upload :size="13" /><span>{{ importing ? t("backup.importing") : t("backup.importBtn") }}</span>
                    </button>
                  </div>
                </div>
                <div class="warn-banner">
                  <AlertTriangle :size="14" /><span>{{ t("backup.warning") }}</span>
                </div>
              </div>
            </section>

            <section class="card-group">
              <h3 class="card-title"><Monitor :size="13" /><span>{{ t("settings.dataGroup") }}</span></h3>
              <div class="card">
                <div class="srow">
                  <div class="srow-meta"><div class="srow-title">{{ t("steam.localStatus") }}</div></div>
                  <span class="pill" :class="config?.steam_logged_in ? 'ok' : ''">{{ steamStateText }}</span>
                </div>
                <div class="srow">
                  <div class="srow-meta">
                    <div class="srow-title">{{ t("settings.dataDir") }}</div>
                    <div class="srow-desc"><span class="mono-pill ellipsis">{{ config?.data_dir || "%APPDATA%\\SkyLauncher" }}</span></div>
                  </div>
                  <div class="srow-ctrl">
                    <button type="button" class="ctrl-btn" :disabled="busy" @click="emit('open-logs')">
                      <FolderOpen :size="13" /><span>{{ t("settings.openLogs") }}</span>
                    </button>
                  </div>
                </div>
                <div class="srow srow-wrap">
                  <div class="srow-meta">
                    <div class="srow-title">{{ t("settings.viewAgreement") }}</div>
                  </div>
                  <div class="srow-ctrl">
                    <button type="button" class="ctrl-btn" :disabled="busy" @click="emit('open-agreement')">
                      <FileText :size="13" /><span>{{ t("settings.viewAgreement") }}</span>
                    </button>
                  </div>
                </div>
              </div>
            </section>

            <section class="card-group">
              <h3 class="card-title"><AlertTriangle :size="13" /><span>{{ t("settings.dangerGroup") }}</span></h3>
              <div class="card card-danger">
                <div class="srow">
                  <div class="srow-meta">
                    <div class="srow-title">{{ t("settings.clearCache") }}</div>
                    <div class="srow-desc">{{ confirmClear ? t("settings.clearCacheConfirm") : t("settings.clearCacheDesc") }}</div>
                  </div>
                  <div class="srow-ctrl">
                    <template v-if="confirmClear">
                      <button type="button" class="ctrl-btn" @click="confirmClear = false">{{ t("actions.cancel") }}</button>
                      <button type="button" class="ctrl-btn danger" :disabled="busy" @click="onConfirmClearCache">
                        {{ t("actions.confirm") }}
                      </button>
                    </template>
                    <button v-else type="button" class="ctrl-btn danger" :disabled="busy" @click="confirmClear = true">
                      <Trash2 :size="13" /><span>{{ t("settings.clearCache") }}</span>
                    </button>
                  </div>
                </div>

                <div class="srow srow-wrap">
                  <div class="srow-meta">
                    <div class="srow-title">{{ t("reset.sectionTitle") }}</div>
                    <div class="srow-desc">{{ confirmReset ? t("reset.confirmText") : t("reset.desc") }}</div>
                  </div>
                  <div class="srow-ctrl">
                    <template v-if="confirmReset">
                      <button type="button" class="ctrl-btn" :disabled="resetting" @click="confirmReset = false">
                        {{ t("reset.cancelBtn") }}
                      </button>
                      <button type="button" class="ctrl-btn danger" :disabled="busy || resetting" @click="onFactoryReset">
                        {{ t("reset.confirmBtn") }}
                      </button>
                    </template>
                    <button v-else type="button" class="ctrl-btn danger" :disabled="busy || resetting" @click="confirmReset = true">
                      <RotateCcw :size="13" /><span>{{ t("reset.btn") }}</span>
                    </button>
                  </div>
                </div>
              </div>
            </section>
          </template>

          <template v-else>
            <section class="card-group">
              <h3 class="card-title"><Info :size="13" /><span>{{ t("about.versionTitle") }}</span></h3>
              <div class="card">
                <div class="srow srow-wrap">
                  <div class="about-brand">
                    <AppLogo :size="32" variant="badge" />
                    <div class="srow-meta">
                      <div class="srow-title">
                        <span>Sky Launcher v{{ displayVersion }}</span>
                        <span v-if="isDevBuild" class="pill prov-dev">{{ t("about.devBadge") }}</span>
                      </div>
                      <div class="srow-desc">{{ t("about.versionLabel") }}: v{{ displayVersion }}</div>
                    </div>
                  </div>
                  <div class="srow-ctrl">
                    <button
                      type="button"
                      class="primary-btn"
                      :disabled="busy || checkingUpdate"
                      @click="onCheckUpdate"
                    >
                      <RefreshCw :size="13" :class="{ spin: checkingUpdate }" />
                      <span>{{ checkingUpdate ? t("about.checking") : t("about.checkBtn") }}</span>
                    </button>
                  </div>
                </div>
                <div class="srow">
                  <div class="srow-meta"><div class="srow-title">{{ t("about.buildLabel") }}</div></div>
                  <span class="mono-pill">{{ displayBuild }}</span>
                </div>
                <div class="srow">
                  <div class="srow-meta"><div class="srow-title">{{ t("about.buildTimeLabel") }}</div></div>
                  <span class="mono-pill">{{ displayBuildTime }}</span>
                </div>
                <div class="srow">
                  <div class="srow-meta"><div class="srow-title">{{ t("about.goVersionLabel") }}</div></div>
                  <span class="mono-pill">{{ displayGoVersion }}</span>
                </div>
              </div>
            </section>

            <section class="card-group">
              <div class="card-head-row">
                <h3 class="card-title"><Shield :size="13" /><span>{{ t("about.provenanceTitle") }}</span></h3>
              </div>
              <div class="card">
                <div class="srow srow-wrap">
                  <div class="srow-meta">
                    <div class="srow-title prov-title">
                      <span class="pill" :class="provenanceBadgeClass">{{ provenanceStatusLabel }}</span>
                      <span v-if="provenanceView?.provenance?.summary" class="prov-summary">
                        {{ provenanceView.provenance.summary }}
                      </span>
                    </div>
                    <div v-if="provenanceView?.provenance?.detail" class="srow-desc">
                      {{ provenanceView.provenance.detail }}
                    </div>
                  </div>
                  <div class="srow-ctrl">
                    <button
                      type="button"
                      class="ctrl-btn"
                      :disabled="provenanceLoading"
                      @click="loadProvenance(true)"
                    >
                      <RefreshCw :size="13" :class="{ spin: provenanceLoading }" />
                      <span>{{ provenanceLoading ? t("about.verifying") : t("about.reverifyBtn") }}</span>
                    </button>
                  </div>
                </div>

                <div class="srow">
                  <div class="srow-meta"><div class="srow-title">{{ t("about.sha256Label") }}</div></div>
                  <button
                    v-if="provSha256"
                    type="button"
                    class="mono-pill copy-pill"
                    :title="provSha256"
                    @click="copySha256(provSha256)"
                  >
                    <span>{{ shortSha256 }}</span>
                    <Check v-if="copiedSha" :size="12" class="copy-ok" />
                    <Copy v-else :size="12" />
                  </button>
                  <span v-else class="mono-pill">—</span>
                </div>

                <div class="srow">
                  <div class="srow-meta"><div class="srow-title">{{ t("about.commitLabel") }}</div></div>
                  <span class="mono-pill" :title="provCommitSha || undefined">{{ shortCommitSha }}</span>
                </div>

                <div class="srow">
                  <div class="srow-meta"><div class="srow-title">{{ t("about.repoLabel") }}</div></div>
                  <span class="mono-pill ellipsis">{{ trustedRepo || "—" }}</span>
                </div>

                <div v-if="provenanceView?.provenance?.run_url" class="srow srow-wrap">
                  <div class="srow-meta">
                    <div class="srow-title">{{ t("about.runLink") }}</div>
                    <div class="srow-desc">
                      <span class="mono-pill ellipsis" :title="provenanceView.provenance.run_url">
                        {{ provenanceView.provenance.run_url }}
                      </span>
                    </div>
                  </div>
                  <div class="srow-ctrl">
                    <button
                      type="button"
                      class="ctrl-btn"
                      @click="onOpenExternal(provenanceView.provenance.run_url!)"
                    >
                      <ExternalLink :size="13" /><span>{{ t("about.runLink") }}</span>
                    </button>
                  </div>
                </div>
              </div>
            </section>

            <section class="card-group">
              <h3 class="card-title"><ExternalLink :size="13" /><span>{{ t("about.linksTitle") }}</span></h3>
              <div class="card">
                <div class="srow srow-wrap">
                  <div class="srow-meta">
                    <div class="srow-title">{{ trustedRepo || "GitHub" }}</div>
                    <div class="srow-desc">
                      <span class="mono-pill ellipsis">{{ githubRepoUrl || githubReleasesUrl || "—" }}</span>
                    </div>
                  </div>
                  <div class="srow-ctrl">
                    <button
                      type="button"
                      class="ctrl-btn"
                      :disabled="!githubRepoUrl"
                      @click="onOpenExternal(githubRepoUrl)"
                    >
                      <ExternalLink :size="13" /><span>{{ t("about.githubRepo") }}</span>
                    </button>
                    <button
                      type="button"
                      class="ctrl-btn"
                      :disabled="!githubReleasesUrl"
                      @click="onOpenExternal(githubReleasesUrl)"
                    >
                      <ExternalLink :size="13" /><span>{{ t("about.githubReleases") }}</span>
                    </button>
                  </div>
                </div>
              </div>
            </section>
          </template>
        </main>
      </div>
    </div>
  </div>
</template>

<style scoped>
.card-title {
  display: flex;
  align-items: center;
  gap: 7px;
}

.about-brand {
  display: flex;
  align-items: center;
  gap: 12px;
  flex: 1;
  min-width: 0;
}

.dim-field {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: var(--dim);
}

.dim-inp {
  width: 82px;
  text-align: center;
}

.dim-sep {
  color: var(--faint);
  font-size: 12px;
}

.pref-fields {
  flex-wrap: wrap;
  gap: 8px 10px;
}

.pref-field {
  display: flex;
  flex-direction: column;
  gap: 4px;
  font-size: 11px;
  color: var(--dim);
}

.prov-title {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.card-head-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.ctrl-btn.sm-btn {
  height: 24px;
  padding: 0 8px;
  font-size: 11.5px;
}

.total-pill {
  color: var(--acc-text);
  border-color: rgba(216, 180, 124, 0.3);
}

.spin {
  animation: settings-spin 0.9s linear infinite;
}

.prov-summary {
  font-size: 13px;
  font-weight: 500;
  color: var(--tx);
}

.pill.prov-verified {
  color: #7fc9a0;
  border-color: rgba(127, 201, 160, 0.34);
  background: rgba(127, 201, 160, 0.12);
}

.pill.prov-dev {
  color: #7db4f5;
  border-color: rgba(125, 180, 245, 0.34);
  background: rgba(125, 180, 245, 0.12);
}

.pill.prov-disabled {
  color: #9aa0ac;
  border-color: rgba(154, 160, 172, 0.28);
  background: rgba(154, 160, 172, 0.1);
}

.pill.prov-unverified {
  color: #f0c272;
  border-color: rgba(240, 194, 114, 0.34);
  background: rgba(240, 194, 114, 0.12);
}

.pill.prov-mismatch {
  color: #e08d7c;
  border-color: rgba(224, 141, 124, 0.36);
  background: rgba(224, 141, 124, 0.12);
}

.copy-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  cursor: pointer;
  transition: background-color 0.15s ease-out, border-color 0.15s ease-out, color 0.15s ease-out;
}

.copy-pill:hover {
  background: rgba(255, 255, 255, 0.09);
  border-color: rgba(255, 255, 255, 0.2);
  color: var(--tx);
}

.copy-ok {
  color: #7fc9a0;
}

.install-subpath {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-top: 4px;
}

@keyframes settings-spin {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}
</style>
