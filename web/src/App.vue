<!-- @summary 启动器主入口：协调账号状态、设置弹层、部分失败确认、Toast 提示与 Console 壳层 -->
<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref } from "vue";
import ShellHost from "./shell/ShellHost.vue";
import type { ShellState, WorkspaceTab } from "./shell/contract";
import AccountDetailView from "./views/AccountDetailView.vue";
import AddAccountModal from "./views/AddAccountModal.vue";
import ProtocolQrModal from "./views/ProtocolQrModal.vue";
import SettingsModal from "./views/SettingsModal.vue";
import TunnelView from "./views/TunnelView.vue";
import LaunchGroupsView from "./views/LaunchGroupsView.vue";
import AccountSettingsModal from "./components/AccountSettingsModal.vue";
import DuplicateMergeModal from "./components/DuplicateMergeModal.vue";
import HintBanner, { type HintBannerItem } from "./components/HintBanner.vue";
import MultiLaunchModal from "./components/MultiLaunchModal.vue";
import PartialLaunchModal from "./components/PartialLaunchModal.vue";
import ReleaseNotice from "./components/ReleaseNotice.vue";
import TitleBar from "./components/TitleBar.vue";
import UpdateModal from "./components/UpdateModal.vue";
import UserAgreementModal from "./components/UserAgreementModal.vue";
import {
  acceptAgreement,
  apiDelete,
  apiGet,
  apiPatch,
  apiPost,
  apiPut,
  createLauncherShortcut,
  getAuthCapabilities,
  getInstallStatus,
  quitApp,
  windowResize,
  type Account,
  type AccountPatch,
  type AddAccountResult,
  type AppConfig,
  type ArrangeResult,
  type AuthChannelCapability,
  type AuthRouteKind,
  type DuplicateRef,
  type InstallStatusView,
  type LaunchFailure,
  type LaunchGroup,
  type LaunchOptions,
  type LaunchResult,
  type ProtocolAuthState,
  type ReleaseLatest,
  type RunningInstance,
  type TunnelStatus,
  type VersionChangelog,
  type WallStatus
} from "./api/client";
import { isSupportedLocale, useI18n, type LocaleCode } from "./i18n";
import { useToast } from "./composables/useToast";
import { useMask } from "./composables/useMask";

const { t, setLocale } = useI18n();
const toast = useToast();
const { maskEnabled, setMask, maskText } = useMask();

const showAdd = ref(false);
const addModalMode = ref<"add" | "bind">("add");
const authCapabilities = ref<AuthChannelCapability[]>([]);
const protocolQrState = ref<{
  show: boolean;
  channel: string;
  intent: "add" | "bind" | "login";
  accountId?: string;
}>({
  show: false,
  channel: "",
  intent: "add"
});
const showSettings = ref(false);
const settingsInitialTab = ref<"general" | "data" | "about">("general");
const installStatus = ref<InstallStatusView | null>(null);
const showAccountSettings = ref(false);
const showMultiLaunch = ref(false);
const showAgreement = ref(false);
const agreementMandatory = ref(false);
const agreementSubmitting = ref(false);
const groupsRefreshKey = ref(0);
const wallOpen = ref(false);
const windowZoomed = ref(false);
const resizeEdges = ["n", "s", "e", "w", "ne", "nw", "se", "sw"] as const;
const lastLaunchOpts = ref<Omit<LaunchOptions, "ids" | "skip_failed">>({});
const partialState = ref<{ show: boolean; failed: LaunchFailure[]; readyIds: string[] }>({
  show: false,
  failed: [],
  readyIds: []
});
const dupMergeState = ref<{ show: boolean; newAccount: Account | null; duplicateOf: DuplicateRef | null }>({
  show: false,
  newAccount: null,
  duplicateOf: null
});
const manualUpdateState = ref<{ open: boolean; latest: ReleaseLatest | null; changelogs: VersionChangelog[] }>({
  open: false,
  latest: null,
  changelogs: []
});

const state = reactive<ShellState>({
  activeTab: "accounts",
  selectedAccountId: "steam-current",
  checkedIds: [],
  accounts: [],
  instances: [],
  config: null,
  tunnel: null,
  health: "...",
  busy: false,
  maskEnabled: false,
  railWidth: 264
});

const selectedAccount = computed(
  () => state.accounts.find((a) => a.id === state.selectedAccountId) || null
);
const selectedInstance = computed(
  () => state.instances.find((i) => i.instance_id === state.selectedAccountId) || null
);
const allTags = computed(() => {
  const s = new Set<string>();
  for (const a of state.accounts) for (const tag of a.tags || []) s.add(tag);
  return Array.from(s);
});
const checkedAccountLabels = computed(() =>
  state.checkedIds.map((id) => {
    if (id === "steam-current") return t("steam.currentAccount");
    const label = state.accounts.find((a) => a.id === id)?.label || id;
    return maskText(label);
  })
);
const duplicateSteamLabels = computed(() => {
  if (!state.checkedIds.includes("steam-current")) return [];
  const checkedSet = new Set(state.checkedIds);
  return state.accounts
    .filter((a) => checkedSet.has(a.id) && a.matches_current_steam === true)
    .map((a) => maskText(a.label));
});

const nowMs = ref(Date.now());
const stoppingIds = reactive(new Set<string>());
const stopCooldownUntil = new Map<string, number>();
let batchStopCooldownUntil = 0;

function canStopInstance(inst: RunningInstance): boolean {
  if (stoppingIds.has(inst.instance_id)) return false;
  if (nowMs.value < (stopCooldownUntil.get(inst.instance_id) || 0)) return false;
  const started = Date.parse(inst.started_at);
  if (!Number.isNaN(started) && nowMs.value - started < 1000) return false;
  return true;
}

async function refreshAll() {
  try {
    const [h, cfg, tun, accs, insts, wall, caps, instStat] = await Promise.all([
      apiGet<{ status: string }>("/api/health"),
      apiGet<AppConfig>("/api/config"),
      apiGet<TunnelStatus>("/api/tunnel/status"),
      apiGet<Account[]>("/api/accounts"),
      apiGet<RunningInstance[]>("/api/instances"),
      apiGet<WallStatus>("/api/wall/status").catch(() => ({ open: false })),
      getAuthCapabilities().catch(() => ({ channels: [] })),
      getInstallStatus().catch(() => null)
    ]);
    state.health = h.status;
    state.config = cfg;
    state.tunnel = tun;
    state.accounts = accs;
    state.instances = insts;
    wallOpen.value = Boolean(wall?.open);
    authCapabilities.value = caps?.channels || [];
    if (instStat) installStatus.value = instStat;
    nowMs.value = Date.now();
    syncRuntimeTimers();
    state.railWidth = cfg.rail_width || 264;
    state.maskEnabled = Boolean(cfg.mask_titles);
    setMask(state.maskEnabled);
    if (isSupportedLocale(cfg.locale)) setLocale(cfg.locale);
    if (state.selectedAccountId !== "steam-current" && !accs.some((a) => a.id === state.selectedAccountId)) {
      state.selectedAccountId = "steam-current";
    }
    if (cfg && cfg.agreement_accepted === false) {
      agreementMandatory.value = true;
      showAgreement.value = true;
    }
  } catch (err) {
    toast.error((err as Error).message);
  }
}

async function refreshRuntime() {
  try {
    const [insts, cfg, wall] = await Promise.all([
      apiGet<RunningInstance[]>("/api/instances"),
      apiGet<AppConfig>("/api/config"),
      apiGet<WallStatus>("/api/wall/status").catch(() => null)
    ]);
    state.instances = insts;
    state.config = cfg;
    if (wall) wallOpen.value = Boolean(wall.open);
    nowMs.value = Date.now();
    syncRuntimeTimers();
  } catch {}
}

async function runAction(fn: () => Promise<void>, okMsg?: string) {
  state.busy = true;
  try {
    await fn();
    if (okMsg) toast.success(okMsg);
  } catch (err) {
    toast.error((err as Error).message);
  } finally {
    state.busy = false;
  }
}

function toggleCheck(id: string) {
  const idx = state.checkedIds.indexOf(id);
  if (idx >= 0) state.checkedIds.splice(idx, 1);
  else state.checkedIds.push(id);
}

function notifySkippedLaunches(res?: LaunchResult) {
  if (!res?.skipped?.length) return;
  for (const sk of res.skipped) {
    if (sk.reason === "already_running") {
      toast.info(t("steam.alreadyRunningSkippedToast", { skipped: maskText(sk.label) }));
      continue;
    }
    if (sk.reason === "launch_breaker") {
      toast.error(t("steam.launchBreakerSkippedToast", { skipped: maskText(sk.label) }));
      continue;
    }
    toast.info(
      t("steam.dedupSkippedToast", {
        skipped: maskText(sk.label),
        kept: maskText(sk.kept_label || "Steam")
      })
    );
  }
}

async function launchIDs(ids: string[], skipFailed = false, opts?: Omit<LaunchOptions, "ids" | "skip_failed">) {
  const effectiveOpts = opts ?? lastLaunchOpts.value;
  if (opts !== undefined) {
    lastLaunchOpts.value = { ...opts };
  }
  const payload: LaunchOptions = { ids, skip_failed: skipFailed, ...effectiveOpts };
  const res = await apiPost<LaunchResult>("/api/launch", payload);
  if (res?.need_confirm && res.failed && res.ready_ids) {
    partialState.value = { show: true, failed: res.failed, readyIds: res.ready_ids };
    return;
  }
  partialState.value.show = false;
  notifySkippedLaunches(res);
  if (res?.instances?.length) {
    const byId = new Map(state.instances.map((i) => [i.instance_id, i]));
    for (const inst of res.instances) {
      byId.set(inst.instance_id, inst);
    }
    state.instances = Array.from(byId.values());
    nowMs.value = Date.now();
    syncRuntimeTimers();
  }
  await refreshRuntime();
  void refreshAll();
  toast.success(t("messages.launched"));
}

function getChannelCapability(channel: string): AuthChannelCapability | undefined {
  return authCapabilities.value.find((c) => c.channel === channel);
}

function channelPrefersProtocol(channel: string): boolean {
  const cap = getChannelCapability(channel);
  if (!cap) return channel === "Steam";
  return cap.default_route === "protocol" && cap.routes.some((r) => r.route === "protocol" && r.available);
}

function hasWebRoute(channel: string): boolean {
  if (!channel) return false;
  const cap = getChannelCapability(channel);
  if (!cap) return channel !== "Steam";
  return cap.routes.some((r) => r.route === "web" && r.available);
}

function channelSupportsCredentials(channel: string): boolean {
  if (!channel) return false;
  const cap = getChannelCapability(channel);
  if (!cap) return channel === "Steam";
  return cap.routes.some((r) => r.route === "protocol" && r.available && Boolean(r.supports_credentials));
}

function runWebAdd(channel: string) {
  return runAction(async () => {
    const res = await apiPost<AddAccountResult>("/api/accounts", { channel });
    showAdd.value = false;
    state.selectedAccountId = res.account.id;
    state.activeTab = "accounts";
    await refreshAll();
    if (res.duplicate_of) {
      dupMergeState.value = {
        show: true,
        newAccount: res.account,
        duplicateOf: res.duplicate_of
      };
    }
  }, t("messages.saved"));
}

function runWebBind(id: string, channel: string, okKey = "accounts.boundOk") {
  return runAction(async () => {
    await apiPost(`/api/accounts/${id}/bind`, { channel });
    showAdd.value = false;
    await refreshAll();
  }, t(okKey));
}

function runWebLogin(id: string, channel?: string) {
  return runAction(async () => {
    await apiPost(`/api/accounts/${id}/login`, { channel: channel || "", silent: false });
    await refreshAll();
  }, t("messages.loginOk"));
}

// OAuth 首次建号或为选中账号绑定备用登录渠道（按选中路线分派网页或应用内协议扫码）
const onAddOrBind = (channel: string, route: AuthRouteKind) => {
  const isBind = addModalMode.value === "bind" && selectedAccount.value;
  if (route === "protocol" || !hasWebRoute(channel)) {
    showAdd.value = false;
    protocolQrState.value = {
      show: true,
      channel,
      intent: isBind ? "bind" : "add",
      accountId: isBind ? selectedAccount.value!.id : undefined
    };
    return;
  }
  if (isBind) {
    return runWebBind(selectedAccount.value!.id, channel);
  }
  return runWebAdd(channel);
};

const onUpdateAccount = (id: string, patch: AccountPatch) =>
  runAction(async () => {
    await apiPatch<Account>(`/api/accounts/${id}`, patch);
    showAccountSettings.value = false;
    await refreshAll();
  }, t("messages.saved"));

const onReorder = (ids: string[]) =>
  runAction(async () => {
    state.accounts = await apiPost<Account[]>("/api/accounts/reorder", { ids });
  }, t("messages.reordered"));

const onLogin = (id: string, channel?: string) => {
  const acc = state.accounts.find((a) => a.id === id);
  const targetChannel = channel || acc?.channel || "";
  if (targetChannel && channelPrefersProtocol(targetChannel)) {
    protocolQrState.value = {
      show: true,
      channel: targetChannel,
      intent: "login",
      accountId: id
    };
    return;
  }
  return runWebLogin(id, targetChannel);
};

const onSetPrimary = (id: string, channel: string) =>
  runAction(async () => {
    await apiPut(`/api/accounts/${id}/primary`, { channel });
    await refreshAll();
  }, t("messages.saved"));

const onRemoveBinding = (id: string, channel: string) =>
  runAction(async () => {
    await apiDelete(`/api/accounts/${id}/bindings/${channel}`);
    await refreshAll();
  }, t("accounts.unboundOk"));

const onSyncLinks = (id: string) =>
  runAction(async () => {
    await apiPost(`/api/accounts/${id}/sync-links`);
    await refreshAll();
  }, t("accounts.syncLinksOk"));

const onAuthorizeLinked = (id: string, channel: string) => {
  if (channelPrefersProtocol(channel)) {
    protocolQrState.value = {
      show: true,
      channel,
      intent: "bind",
      accountId: id
    };
    return;
  }
  return runWebBind(id, channel, "accounts.authorizedOk");
};

async function onProtocolQrCompleted(res: ProtocolAuthState) {
  if (res.intent === "add" && res.account) {
    state.selectedAccountId = res.account.id;
    state.activeTab = "accounts";
  }
  await refreshAll();
  if (res.intent === "add") {
    toast.success(t("messages.saved"));
    if (res.duplicate_of && res.account) {
      dupMergeState.value = {
        show: true,
        newAccount: res.account,
        duplicateOf: res.duplicate_of
      };
    }
  } else if (res.intent === "bind") {
    toast.success(t("accounts.boundOk"));
  } else {
    toast.success(t("messages.loginOk"));
  }
}

function onProtocolQrFallbackWeb() {
  const { channel, intent, accountId } = protocolQrState.value;
  if (!hasWebRoute(channel)) return;
  if (intent === "login" && accountId) {
    void runWebLogin(accountId, channel);
  } else if (intent === "bind" && accountId) {
    void runWebBind(accountId, channel);
  } else if (channel) {
    void runWebAdd(channel);
  }
}

const onMergeAccount = (targetId: string, sourceId: string) =>
  runAction(async () => {
    await apiPost("/api/accounts/merge", { target_id: targetId, source_id: sourceId });
    state.checkedIds = state.checkedIds.filter((x) => x !== sourceId);
    await refreshAll();
  }, t("accounts.mergedOk"));

const onConfirmDupMerge = (targetId: string, sourceId: string) =>
  runAction(async () => {
    await apiPost("/api/accounts/merge", { target_id: targetId, source_id: sourceId });
    dupMergeState.value = { show: false, newAccount: null, duplicateOf: null };
    state.checkedIds = state.checkedIds.filter((x) => x !== sourceId);
    state.selectedAccountId = targetId;
    await refreshAll();
  }, t("accounts.mergedOk"));

const onLaunchOne = (id: string) => runAction(() => launchIDs([id], false, {}));
const onLaunchBatch = () => {
  if (state.checkedIds.length > 1) {
    showMultiLaunch.value = true;
    return;
  }
  if (state.checkedIds.length === 1) {
    void runAction(() => launchIDs([...state.checkedIds], false, {}));
  }
};
const onConfirmMultiLaunch = (opts: Omit<LaunchOptions, "ids" | "skip_failed">) =>
  runAction(async () => {
    showMultiLaunch.value = false;
    await launchIDs([...state.checkedIds], false, opts);
  });
const onConfirmPartial = () => runAction(() => launchIDs(partialState.value.readyIds, true, lastLaunchOpts.value));
const onArrange = (mode: string) =>
  runAction(async () => {
    const res = await apiPost<ArrangeResult>("/api/arrange", {
      mode,
      small_window: Boolean(state.config?.small_window)
    });
    if (res?.reason) {
      toast.info(res.reason);
    } else {
      toast.success(t("messages.arrangedOk"));
    }
  });

const onToggleWall = () =>
  runAction(async () => {
    const res = await apiPost<WallStatus>("/api/wall/toggle");
    wallOpen.value = Boolean(res?.open);
  });

async function onGroupLaunched(res: LaunchResult, group: LaunchGroup) {
  notifySkippedLaunches(res);
  if (res?.instances?.length) {
    const byId = new Map(state.instances.map((i) => [i.instance_id, i]));
    for (const inst of res.instances) byId.set(inst.instance_id, inst);
    state.instances = Array.from(byId.values());
    nowMs.value = Date.now();
    syncRuntimeTimers();
  }
  if (group.auto_wall) wallOpen.value = true;
  await refreshRuntime();
}

async function onStop(id: string) {
  const now = Date.now();
  if (stoppingIds.has(id) || now < (stopCooldownUntil.get(id) || 0)) return;
  const inst = state.instances.find((i) => i.instance_id === id);
  if (inst) {
    const started = Date.parse(inst.started_at);
    if (!Number.isNaN(started) && now - started < 1000) return;
  }

  stopCooldownUntil.set(id, now + 1000);
  stoppingIds.add(id);
  nowMs.value = now;
  syncRuntimeTimers();

  try {
    await apiPost(`/api/instances/${id}/stop`);
    await refreshRuntime();
    toast.success(t("messages.stopped"));
  } catch (err) {
    toast.error((err as Error).message);
  } finally {
    const remaining = Math.max(0, (stopCooldownUntil.get(id) || 0) - Date.now());
    const release = () => {
      stoppingIds.delete(id);
      nowMs.value = Date.now();
      syncRuntimeTimers();
    };
    if (remaining > 0) {
      window.setTimeout(release, remaining);
    } else {
      release();
    }
  }
}

async function onStopBatch() {
  const now = Date.now();
  if (now < batchStopCooldownUntil) return;

  const checkedSet = new Set(state.checkedIds);
  const targets = state.instances.filter((inst) => checkedSet.has(inst.instance_id) && canStopInstance(inst));
  if (!targets.length) return;

  batchStopCooldownUntil = now + 1000;
  nowMs.value = now;
  const targetIds = targets.map((t) => t.instance_id);
  for (const id of targetIds) {
    stopCooldownUntil.set(id, now + 1000);
    stoppingIds.add(id);
  }
  syncRuntimeTimers();

  try {
    const results = await Promise.allSettled(targetIds.map((id) => apiPost(`/api/instances/${id}/stop`)));
    await refreshRuntime();
    const firstRejected = results.find((r): r is PromiseRejectedResult => r.status === "rejected");
    if (firstRejected) {
      toast.error((firstRejected.reason as Error)?.message || String(firstRejected.reason));
    } else {
      toast.success(t("messages.stopped"));
    }
  } catch (err) {
    toast.error((err as Error).message);
  } finally {
    const remaining = Math.max(0, now + 1000 - Date.now());
    const release = () => {
      for (const id of targetIds) stoppingIds.delete(id);
      nowMs.value = Date.now();
      syncRuntimeTimers();
    };
    if (remaining > 0) {
      window.setTimeout(release, remaining);
    } else {
      release();
    }
  }
}

const onDelete = (id: string) =>
  runAction(async () => {
    await apiDelete(`/api/accounts/${id}`);
    state.checkedIds = state.checkedIds.filter((x) => x !== id);
    await refreshAll();
  }, t("messages.deleted"));

const onDeleteBatch = () =>
  runAction(async () => {
    const targets = state.checkedIds.filter((id) => id !== "steam-current");
    for (const id of targets) await apiDelete(`/api/accounts/${id}`);
    state.checkedIds = [];
    await refreshAll();
  }, t("messages.deleted"));

const onSavePatch = (patch: Partial<AppConfig>) =>
  runAction(async () => {
    if (!state.config) return;
    state.config = await apiPut<AppConfig>("/api/config", { ...state.config, ...patch });
  }, t("messages.saved"));

const onDetect = () =>
  runAction(async () => {
    state.config = await apiPost<AppConfig>("/api/config/detect-game");
  }, t("messages.detected"));

const onPickFolder = (field: "game_dir" | "mirror_root") =>
  runAction(async () => {
    const res = await apiPost<{ path: string }>("/api/tools/pick-folder", {
      title: t(`settings.${field === "game_dir" ? "gameDir" : "mirrorRoot"}`)
    });
    if (res?.path && state.config) {
      state.config = await apiPut<AppConfig>("/api/config", { ...state.config, [field]: res.path });
      toast.success(t("messages.saved"));
    }
  });

const onOpenLogs = () => runAction(() => apiPost("/api/tools/open-logs"));
const onClearCache = () => runAction(() => apiPost("/api/tools/clear-cache"), t("messages.cacheCleared"));

function persistConfigPatch(patch: Partial<AppConfig>) {
  if (!state.config) return;
  void apiPut<AppConfig>("/api/config", { ...state.config, ...patch })
    .then((cfg) => { state.config = cfg; })
    .catch(() => {});
}

function toggleMask() {
  const next = !maskEnabled.value;
  setMask(next);
  state.maskEnabled = next;
  persistConfigPatch({ mask_titles: next });
  toast.info(t(next ? "settings.maskOn" : "settings.maskOff"));
}

function onChangeLocale(loc: LocaleCode) {
  setLocale(loc);
  persistConfigPatch({ locale: loc });
}

const hasModalOpen = computed(
  () =>
    showAgreement.value ||
    showSettings.value ||
    showAdd.value ||
    protocolQrState.value.show ||
    showAccountSettings.value ||
    showMultiLaunch.value ||
    manualUpdateState.value.open ||
    partialState.value.show ||
    dupMergeState.value.show
);

const showHints = computed(
  () => Boolean(state.config) && state.config?.agreement_accepted !== false && !hasModalOpen.value
);

const hintItems = computed<HintBannerItem[]>(() => {
  const cfg = state.config;
  if (!cfg) return [];
  const items: HintBannerItem[] = [];
  if (!cfg.game_valid) {
    items.push({
      id: "no-game-dir",
      tone: "warn",
      message: t("hints.noGameDir"),
      actionLabel: t("hints.noGameDirAction"),
      actionKey: "open-settings"
    });
  }
  if (cfg.game_valid && !cfg.same_drive_ok) {
    items.push({
      id: "cross-drive",
      tone: "warn",
      message: t("hints.crossDrive"),
      actionLabel: t("hints.crossDriveAction"),
      actionKey: "open-settings"
    });
  }
  if (cfg.steam_mode === "native" && !cfg.steam_logged_in) {
    items.push({
      id: "steam-not-logged-in",
      tone: "warn",
      message: t("hints.steamNotLoggedIn"),
      actionLabel: t("hints.steamNotLoggedInAction"),
      actionKey: "open-settings"
    });
  }
  const inst = installStatus.value;
  if (inst?.launcher_shortcut_exists && inst.launcher_shortcut_stale) {
    items.push({
      id: "shortcut-stale",
      tone: "warn",
      message: t("hints.shortcutStale"),
      actionLabel: t("hints.shortcutStaleAction"),
      actionKey: "update-launcher-shortcut"
    });
  }
  if (inst && !inst.is_dev_build && !inst.is_managed && inst.in_volatile_dir) {
    items.push({
      id: "volatile-dir",
      tone: "info",
      message: t("hints.volatileDir"),
      actionLabel: t("hints.volatileDirAction"),
      actionKey: "open-settings-data"
    });
  }
  if (state.accounts.length === 0) {
    items.push({
      id: "no-accounts",
      tone: "info",
      message: t("hints.noAccounts"),
      actionLabel: t("hints.noAccountsAction"),
      actionKey: "add-account"
    });
  }
  const dupAccounts = state.accounts.filter((a) => (a.duplicates?.length || 0) > 0);
  if (dupAccounts.length > 0) {
    items.push({
      id: "duplicates",
      tone: "warn",
      message: t("hints.duplicates", {
        count: dupAccounts.length,
        n: dupAccounts.length,
        name: maskText(dupAccounts[0].label)
      }),
      actionLabel: t("hints.duplicatesAction"),
      actionKey: "focus-account",
      payload: dupAccounts[0].id
    });
  }
  const needRelogin = state.accounts
    .filter((a) => (!a.token_valid && !a.session_saved) || Boolean(a.last_error))
    .slice(0, 3);
  for (const a of needRelogin) {
    items.push({
      id: `need-relogin-${a.id}`,
      tone: "warn",
      message: t("hints.needRelogin", {
        name: maskText(a.label),
        label: maskText(a.label),
        channel: a.channel
      }),
      actionLabel: t("hints.needReloginAction"),
      actionKey: "focus-account",
      payload: a.id
    });
  }
  return items;
});

function openSettingsModal(tab: "general" | "data" | "about" = "general") {
  settingsInitialTab.value = tab;
  showSettings.value = true;
}

function onInstallStatusChanged(status: InstallStatusView) {
  installStatus.value = status;
}

function onHintAction(arg: HintBannerItem | string, maybePayload?: string) {
  const actionKey = typeof arg === "string" ? arg : arg.actionKey;
  const payload = typeof arg === "string" ? maybePayload : arg.payload;
  if (actionKey === "open-settings") {
    openSettingsModal("general");
  } else if (actionKey === "open-settings-data") {
    openSettingsModal("data");
  } else if (actionKey === "update-launcher-shortcut") {
    void runAction(async () => {
      await createLauncherShortcut();
      const next = await getInstallStatus().catch(() => null);
      if (next) installStatus.value = next;
    }, t("install.shortcutUpdatedOk"));
  } else if (actionKey === "add-account") {
    addModalMode.value = "add";
    showAdd.value = true;
  } else if (actionKey === "focus-account") {
    state.activeTab = "accounts";
    if (payload) state.selectedAccountId = payload;
  }
}

function onOpenAgreement() {
  agreementMandatory.value = false;
  showAgreement.value = true;
}

function onOpenManualUpdate(payload: { latest: ReleaseLatest; changelogs: VersionChangelog[] }) {
  showSettings.value = false;
  manualUpdateState.value = {
    open: true,
    latest: payload.latest,
    changelogs: payload.changelogs || []
  };
}

function onConfigUpdated(cfg: AppConfig) {
  state.config = cfg;
}

async function onAcceptAgreement() {
  if (agreementSubmitting.value) return;
  agreementSubmitting.value = true;
  try {
    state.config = await acceptAgreement();
    showAgreement.value = false;
    agreementMandatory.value = false;
  } catch (err) {
    toast.error((err as Error).message);
  } finally {
    agreementSubmitting.value = false;
  }
}

async function onDeclineAgreement() {
  if (agreementSubmitting.value) return;
  agreementSubmitting.value = true;
  try {
    await quitApp();
  } catch (err) {
    toast.error((err as Error).message);
  } finally {
    agreementSubmitting.value = false;
  }
}

function onCloseAgreement() {
  if (agreementMandatory.value) return;
  showAgreement.value = false;
}

function onResizeEdgeDown(edge: string, e: PointerEvent) {
  if (e.button !== 0) return;
  e.preventDefault();
  window.getSelection()?.removeAllRanges();
  void windowResize(edge).catch(() => {});
}

async function onDataChanged() {
  groupsRefreshKey.value += 1;
  await refreshAll();
  const validIds = new Set(["steam-current", ...state.accounts.map((a) => a.id)]);
  state.checkedIds = state.checkedIds.filter((id) => validIds.has(id));
}

let pollTimer: number | undefined;
let pollIntervalMs = 0;
let tickTimer: number | undefined;

function needsFastTick(): boolean {
  const now = Date.now();
  if (stopCooldownUntil.size > 0) {
    for (const [id, until] of stopCooldownUntil) {
      if (until > now) return true;
      stopCooldownUntil.delete(id);
    }
  }
  return state.instances.some((inst) => {
    if (inst.status === "starting") return true;
    const started = Date.parse(inst.started_at);
    return !Number.isNaN(started) && now - started < 1500;
  });
}

function syncRuntimeTimers() {
  if (needsFastTick()) {
    if (tickTimer === undefined) {
      tickTimer = window.setInterval(() => {
        nowMs.value = Date.now();
        if (!needsFastTick() && tickTimer !== undefined) {
          clearInterval(tickTimer);
          tickTimer = undefined;
        }
      }, 250);
    }
  } else if (tickTimer !== undefined) {
    clearInterval(tickTimer);
    tickTimer = undefined;
  }

  const nextPollMs = state.instances.some((i) => i.status === "starting") ? 1000 : 2500;
  if (pollTimer === undefined || pollIntervalMs !== nextPollMs) {
    if (pollTimer !== undefined) clearInterval(pollTimer);
    pollIntervalMs = nextPollMs;
    pollTimer = window.setInterval(() => void refreshRuntime(), nextPollMs);
  }
}

onMounted(() => {
  void refreshAll();
  syncRuntimeTimers();
});
onUnmounted(() => {
  if (pollTimer !== undefined) clearInterval(pollTimer);
  if (tickTimer !== undefined) clearInterval(tickTimer);
});
</script>

<template>
  <div class="app-frame">
    <TitleBar v-model:zoomed="windowZoomed" />

    <div class="app-body">
      <ShellHost
        :state="state"
        :can-stop-instance="canStopInstance"
        @select-tab="(tab: WorkspaceTab) => (state.activeTab = tab)"
        @select-account="(id: string) => (state.selectedAccountId = id)"
        @toggle-check="toggleCheck"
        @set-checked="(ids: string[]) => (state.checkedIds = ids)"
        @open-add="addModalMode = 'add'; showAdd = true"
        @open-settings="openSettingsModal('general')"
        @launch-batch="onLaunchBatch"
        @stop-batch="onStopBatch"
        @delete-batch="onDeleteBatch"
        @reorder-accounts="onReorder"
        @toggle-mask="toggleMask"
        @save-rail-width="(w: number) => { state.railWidth = w; persistConfigPatch({ rail_width: w }); }"
        @change-locale="onChangeLocale"
      >
        <div v-if="showHints && hintItems.length > 0" class="hint-overlay">
          <HintBanner :items="hintItems" @action="onHintAction" />
        </div>

        <AccountDetailView
          v-if="state.activeTab === 'accounts'"
          :account-id="state.selectedAccountId"
          :account="selectedAccount"
          :all-tags="allTags"
          :instance="selectedInstance"
          :instances="state.instances"
          :config="state.config"
          :busy="state.busy"
          :wall-open="wallOpen"
          :can-stop-instance="canStopInstance"
          @launch="onLaunchOne"
          @login="onLogin"
          @stop="onStop"
          @delete="onDelete"
          @open-settings="showAccountSettings = true"
          @open-app-settings="openSettingsModal('general')"
          @open-bind="addModalMode = 'bind'; showAdd = true"
          @sync-links="onSyncLinks"
          @authorize-linked="onAuthorizeLinked"
          @set-primary="onSetPrimary"
          @remove-binding="onRemoveBinding"
          @merge-account="onMergeAccount"
          @update-tags="onUpdateAccount"
          @arrange="onArrange"
          @toggle-small-window="onSavePatch({ small_window: !state.config?.small_window })"
          @toggle-wall="onToggleWall"
        />
        <LaunchGroupsView
          v-else-if="state.activeTab === 'groups'"
          :key="groupsRefreshKey"
          :accounts="state.accounts"
          :instances="state.instances"
          :config="state.config"
          :busy="state.busy"
          @group-launched="onGroupLaunched"
        />
        <TunnelView v-else :tunnel="state.tunnel" :config="state.config" :busy="state.busy" @save-patch="onSavePatch" />

        <AddAccountModal
          v-model:show="showAdd"
          :busy="state.busy"
          :mode="addModalMode"
          :capabilities="authCapabilities"
          :bound-channels="addModalMode === 'bind' ? (selectedAccount?.bindings || []).filter((b) => b.authorized).map((b) => b.channel) : []"
          :linked-channels="addModalMode === 'bind' ? (selectedAccount?.bindings || []).filter((b) => !b.authorized).map((b) => b.channel) : []"
          @submit="onAddOrBind"
        />
        <ProtocolQrModal
          v-model:show="protocolQrState.show"
          :channel="protocolQrState.channel"
          :intent="protocolQrState.intent"
          :account-id="protocolQrState.accountId"
          :allow-web-fallback="hasWebRoute(protocolQrState.channel)"
          :supports-credentials="channelSupportsCredentials(protocolQrState.channel)"
          @completed="onProtocolQrCompleted"
          @fallback-web="onProtocolQrFallbackWeb"
        />
        <SettingsModal
          v-model:show="showSettings"
          :config="state.config"
          :busy="state.busy"
          :initial-tab="settingsInitialTab"
          @save-patch="onSavePatch"
          @detect="onDetect"
          @pick-folder="onPickFolder"
          @open-logs="onOpenLogs"
          @clear-cache="onClearCache"
          @change-locale="onChangeLocale"
          @data-changed="onDataChanged"
          @open-agreement="onOpenAgreement"
          @open-update="onOpenManualUpdate"
          @install-status-changed="onInstallStatusChanged"
        />
        <AccountSettingsModal v-model:show="showAccountSettings" :account="selectedAccount" :busy="state.busy" @save="onUpdateAccount" />
        <MultiLaunchModal
          :show="showMultiLaunch"
          :count="state.checkedIds.length"
          :account-labels="checkedAccountLabels"
          :duplicate-steam-labels="duplicateSteamLabels"
          :config="state.config"
          :busy="state.busy"
          @close="showMultiLaunch = false"
          @confirm="onConfirmMultiLaunch"
        />
        <PartialLaunchModal
          v-model:show="partialState.show"
          :failed="partialState.failed"
          :ready-count="partialState.readyIds.length"
          :busy="state.busy"
          @confirm-skip="onConfirmPartial"
        />
        <DuplicateMergeModal
          v-model:show="dupMergeState.show"
          :new-account="dupMergeState.newAccount"
          :duplicate-of="dupMergeState.duplicateOf"
          :busy="state.busy"
          @merge="onConfirmDupMerge"
        />
        <UpdateModal
          :open="manualUpdateState.open"
          :latest="manualUpdateState.latest"
          :changelogs="manualUpdateState.changelogs"
          :current-version="state.config?.app_version || ''"
          :current-build="state.config?.app_build || 0"
          :allow-dismiss="false"
          @close="manualUpdateState.open = false"
          @dismiss="manualUpdateState.open = false"
        />
        <ReleaseNotice
          :config="state.config"
          :enabled="Boolean(state.config && state.config.agreement_accepted !== false)"
          @config-updated="onConfigUpdated"
        />
        <UserAgreementModal
          :open="showAgreement"
          :mandatory="agreementMandatory"
          :submitting="agreementSubmitting"
          @accept="onAcceptAgreement"
          @decline="onDeclineAgreement"
          @close="onCloseAgreement"
        />
      </ShellHost>
    </div>

    <template v-if="!windowZoomed">
      <div
        v-for="edge in resizeEdges"
        :key="edge"
        class="win-resize-edge"
        :class="`edge-${edge}`"
        @pointerdown="onResizeEdgeDown(edge, $event)"
      />
    </template>
  </div>
</template>

<style scoped>
.app-frame {
  height: 100vh;
  display: flex;
  flex-direction: column;
  overflow: hidden;
  user-select: none;
  -webkit-user-select: none;
}

.app-body {
  flex: 1;
  min-height: 0;
  position: relative;
}

.hint-overlay {
  position: fixed;
  top: 50px;
  left: 56px;
  right: 0;
  z-index: 45;
  display: flex;
  justify-content: center;
  padding: 0 20px;
  pointer-events: none;
}

.hint-overlay > * {
  pointer-events: auto;
  max-width: 640px;
}

.win-resize-edge {
  position: fixed;
  z-index: 900;
}
.win-resize-edge.edge-n { top: 0; left: 8px; right: 8px; height: 5px; cursor: ns-resize; }
.win-resize-edge.edge-s { bottom: 0; left: 8px; right: 8px; height: 5px; cursor: ns-resize; }
.win-resize-edge.edge-w { left: 0; top: 8px; bottom: 8px; width: 5px; cursor: ew-resize; }
.win-resize-edge.edge-e { right: 0; top: 8px; bottom: 8px; width: 5px; cursor: ew-resize; }
.win-resize-edge.edge-nw { top: 0; left: 0; width: 8px; height: 8px; cursor: nwse-resize; }
.win-resize-edge.edge-ne { top: 0; right: 0; width: 8px; height: 8px; cursor: nesw-resize; }
.win-resize-edge.edge-sw { bottom: 0; left: 0; width: 8px; height: 8px; cursor: nesw-resize; }
.win-resize-edge.edge-se { bottom: 0; right: 0; width: 8px; height: 8px; cursor: nwse-resize; }
</style>
