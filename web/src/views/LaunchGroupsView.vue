<!-- @summary 减负版多开启动组与多容器编排视图（左列分组列表 + 右侧容器/自由窗编辑器与多屏画布） -->
<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import {
  AppWindow,
  ChevronDown,
  ChevronUp,
  Crosshair,
  ExternalLink,
  Layers,
  LayoutGrid,
  LayoutPanelTop,
  Maximize2,
  Monitor,
  PanelLeft,
  Play,
  Plus,
  Save,
  Star,
  Trash2,
  X
} from "lucide-vue-next";
import { NPopconfirm } from "naive-ui";
import {
  apiDelete,
  apiGet,
  apiPost,
  createGroupShortcut,
  type Account,
  type AppConfig,
  type CapturedRectsResult,
  type DockContainer,
  type LaunchGroup,
  type LaunchResult,
  type LayoutPlanResult,
  type MonitorInfo,
  type RunningInstance
} from "../api/client";
import { useI18n } from "../i18n";
import { useToast } from "../composables/useToast";
import { useMask } from "../composables/useMask";
import ChannelIcon from "../components/ChannelIcon.vue";
import LayoutMiniThumb from "../components/LayoutMiniThumb.vue";
import MultiMonitorCanvas from "../components/MultiMonitorCanvas.vue";

const props = defineProps<{
  accounts: Account[];
  instances: RunningInstance[];
  config: AppConfig | null;
  busy: boolean;
}>();

const emit = defineEmits<{
  (e: "group-launched", res: LaunchResult, group: LaunchGroup): void;
}>();

const { t } = useI18n();
const toast = useToast();
const { maskText } = useMask();

const groups = ref<LaunchGroup[]>([]);
const selectedId = ref("");
const draft = ref<LaunchGroup | null>(null);
const activeDockIdx = ref(0);
const monitors = ref<MonitorInfo[]>([]);
const freePlan = ref<LayoutPlanResult | null>(null);
const saving = ref(false);
const launchingId = ref("");
const shortcuttingId = ref("");
const dirty = ref(false);

const accountOptions = computed(() => [
  { id: "steam-current", label: t("steam.currentAccount"), channel: "Steam" },
  ...props.accounts.map((a) => ({ id: a.id, label: maskText(a.label), channel: a.channel }))
]);

const accountLabel = (id: string) => accountOptions.value.find((a) => a.id === id)?.label || id;
const accountChannel = (id: string) => accountOptions.value.find((a) => a.id === id)?.channel || "";

function cloneGroup(g: LaunchGroup): LaunchGroup {
  return {
    ...g,
    slots: (g.slots || []).map((s) => ({ ...s })),
    docks: (g.docks || []).map((d) => ({
      ...d,
      primary_keys: [...(d.primary_keys || [])],
      account_ids: [...(d.account_ids || [])]
    }))
  };
}

function monitorWorkAreaFor(target: string) {
  if (target === "secondary") {
    const sec = monitors.value.find((m) => !m.primary);
    if (sec) return sec.work_area;
  }
  const pri = monitors.value.find((m) => m.primary) || monitors.value[0];
  return pri?.work_area || { x: 0, y: 0, w: 1920, h: 1040 };
}

function makeDefaultDock(index: number, accountIds: string[]): DockContainer {
  const wa = monitorWorkAreaFor("primary");
  return {
    id: `dock-${Math.random().toString(36).slice(2, 8)}`,
    name: t("groups.containerDefaultName", { n: index + 1 }),
    monitor: "primary",
    x: wa.x,
    y: wa.y,
    w: wa.w,
    h: wa.h,
    preset: "auto",
    auto_swap_focus: true,
    primary_keys: accountIds.length > 0 ? [accountIds[0]] : [],
    account_ids: [...accountIds],
    layout_json: ""
  };
}

function selectGroup(g: LaunchGroup) {
  selectedId.value = g.id;
  draft.value = cloneGroup(g);
  activeDockIdx.value = 0;
  dirty.value = false;
}

function confirmDiscardIfDirty(): boolean {
  if (!dirty.value) return true;
  return window.confirm(t("groups.unsavedSwitchConfirm"));
}

function onSelectGroup(g: LaunchGroup) {
  if (draft.value?.id === g.id) return;
  if (!confirmDiscardIfDirty()) return;
  selectGroup(g);
}

function onNewGroup() {
  if (!confirmDiscardIfDirty()) return;
  createNewGroup();
}

async function loadInitial() {
  try {
    const [grpList, monList] = await Promise.all([
      apiGet<LaunchGroup[]>("/api/groups"),
      apiGet<MonitorInfo[]>("/api/monitors").catch(() => [])
    ]);
    monitors.value = monList.length
      ? monList
      : [{ index: 0, primary: true, work_area: { x: 0, y: 0, w: 1920, h: 1040 }, bounds: { x: 0, y: 0, w: 1920, h: 1080 } }];
    groups.value = grpList || [];
    const target = groups.value.find((g) => g.id === selectedId.value) || groups.value[0];
    if (target) selectGroup(target);
    else draft.value = null;
  } catch (err) {
    toast.error((err as Error).message);
  }
}

async function refreshMonitors() {
  try {
    const list = await apiGet<MonitorInfo[]>("/api/monitors");
    if (list?.length) monitors.value = list;
  } catch (err) {
    toast.error((err as Error).message);
  }
}

function createNewGroup() {
  const defaultIds = props.accounts.slice(0, 3).map((a) => a.id);
  if (defaultIds.length === 0) defaultIds.push("steam-current");
  const wa = monitorWorkAreaFor("primary");
  selectedId.value = "";
  draft.value = {
    id: "",
    name: t("groups.defaultName"),
    mode: "dock",
    layout_mode: "tile",
    small_window: Boolean(props.config?.small_window),
    stop_first: false,
    auto_wall: false,
    auto_enter: Boolean(props.config?.auto_enter ?? true),
    screen_w: wa.w,
    screen_h: wa.h,
    slots: defaultIds.map((id) => ({ account_id: id, enabled: true })),
    docks: [makeDefaultDock(0, defaultIds)],
    created_at: "",
    updated_at: ""
  };
  activeDockIdx.value = 0;
  dirty.value = true;
}

const activeDock = computed(() => {
  if (!draft.value?.docks?.length) return null;
  const idx = Math.max(0, Math.min(activeDockIdx.value, draft.value.docks.length - 1));
  return draft.value.docks[idx] || null;
});

const enabledSlots = computed(() => (draft.value?.slots || []).filter((s) => s.enabled));
const isAccountSelected = (id: string) => Boolean(draft.value?.slots.some((s) => s.account_id === id && s.enabled));

function setGroupMode(mode: "dock" | "free" | "fullscreen") {
  if (!draft.value) return;
  draft.value.mode = mode;
  if (mode === "dock" && (!draft.value.docks || draft.value.docks.length === 0)) {
    draft.value.docks = [makeDefaultDock(0, enabledSlots.value.map((s) => s.account_id))];
    activeDockIdx.value = 0;
  }
  dirty.value = true;
}

function toggleSlotAccount(id: string) {
  if (!draft.value) return;
  const idx = draft.value.slots.findIndex((s) => s.account_id === id);
  if (idx >= 0) {
    draft.value.slots.splice(idx, 1);
    for (const d of draft.value.docks || []) {
      d.account_ids = d.account_ids.filter((x) => x !== id);
      d.primary_keys = (d.primary_keys || []).filter((x) => x !== id);
    }
  } else {
    draft.value.slots.push({ account_id: id, enabled: true });
    if (draft.value.mode === "dock" && activeDock.value && !activeDock.value.account_ids.includes(id)) {
      activeDock.value.account_ids.push(id);
    }
  }
  dirty.value = true;
}

function moveSlot(idx: number, delta: number) {
  if (!draft.value) return;
  const next = idx + delta;
  if (next < 0 || next >= draft.value.slots.length) return;
  const list = draft.value.slots;
  [list[idx], list[next]] = [list[next], list[idx]];
  const order = new Map(list.map((s, i) => [s.account_id, i]));
  for (const dock of draft.value.docks || []) {
    dock.account_ids = [...dock.account_ids].sort(
      (a, b) => (order.get(a) ?? Number.MAX_SAFE_INTEGER) - (order.get(b) ?? Number.MAX_SAFE_INTEGER)
    );
  }
  dirty.value = true;
}

function isPrimarySlot(id: string): boolean {
  if (!draft.value) return false;
  if (draft.value.mode === "dock" && activeDock.value) {
    return (activeDock.value.primary_keys || []).includes(id);
  }
  return draft.value.slots[0]?.account_id === id;
}

function togglePrimarySlot(id: string) {
  if (!draft.value) return;
  if (draft.value.mode === "dock" && activeDock.value) {
    if (activeDock.value.preset === "grid") return;
    if (activeDock.value.preset === "dual") {
      const keys = activeDock.value.primary_keys || [];
      activeDock.value.primary_keys = keys.includes(id)
        ? keys.filter((k) => k !== id)
        : [id, ...keys].slice(0, 2);
    } else {
      activeDock.value.primary_keys = [id];
    }
  } else {
    const idx = draft.value.slots.findIndex((s) => s.account_id === id);
    if (idx > 0) {
      const [item] = draft.value.slots.splice(idx, 1);
      draft.value.slots.unshift(item);
    }
  }
  dirty.value = true;
}

function setDockPreset(p: "grid" | "auto" | "top" | "right" | "dual") {
  if (!activeDock.value) return;
  activeDock.value.preset = p;
  activeDock.value.layout_json = "";
  const keys = activeDock.value.primary_keys || [];
  if (p === "grid") {
    activeDock.value.primary_keys = [];
  } else if (p === "dual") {
    activeDock.value.primary_keys = keys.slice(0, 2);
  } else {
    activeDock.value.primary_keys =
      keys.length > 0
        ? [keys[0]]
        : activeDock.value.account_ids.length > 0
          ? [activeDock.value.account_ids[0]]
          : [];
  }
  dirty.value = true;
}

function addDockContainer() {
  if (!draft.value) return;
  if (!draft.value.docks) draft.value.docks = [];
  const idx = draft.value.docks.length;
  const used = new Set(draft.value.docks.flatMap((d) => d.account_ids));
  const unassigned = enabledSlots.value.map((s) => s.account_id).filter((id) => !used.has(id));
  const dock = makeDefaultDock(idx, unassigned);
  const wa = monitorWorkAreaFor("primary");
  const w = Math.max(480, Math.min(1100, wa.w - 120));
  const h = Math.max(320, Math.min(680, wa.h - 100));
  const x = Math.max(wa.x, Math.min(wa.x + Math.max(0, wa.w - w), wa.x + idx * 56));
  const y = Math.max(wa.y, Math.min(wa.y + Math.max(0, wa.h - h), wa.y + idx * 56));
  dock.monitor = "custom";
  dock.x = x;
  dock.y = y;
  dock.w = w;
  dock.h = h;
  draft.value.docks.push(dock);
  activeDockIdx.value = draft.value.docks.length - 1;
  dirty.value = true;
}

function removeDockContainer(idx: number) {
  if (!draft.value?.docks || draft.value.docks.length <= 1) return;
  draft.value.docks.splice(idx, 1);
  activeDockIdx.value = Math.max(0, Math.min(activeDockIdx.value, draft.value.docks.length - 1));
  dirty.value = true;
}

function setDockMonitor(target: "primary" | "secondary" | "custom") {
  if (!activeDock.value) return;
  activeDock.value.monitor = target;
  if (target !== "custom") {
    const wa = monitorWorkAreaFor(target);
    activeDock.value.x = wa.x;
    activeDock.value.y = wa.y;
    activeDock.value.w = wa.w;
    activeDock.value.h = wa.h;
  }
  dirty.value = true;
}

function onUpdateDockRect(idx: number, rect: { x: number; y: number; w: number; h: number }) {
  const dock = draft.value?.docks?.[idx];
  if (!dock) return;
  dock.monitor = "custom";
  dock.x = rect.x;
  dock.y = rect.y;
  dock.w = rect.w;
  dock.h = rect.h;
  dirty.value = true;
}

function toggleDockAccount(id: string) {
  if (!activeDock.value) return;
  const idx = activeDock.value.account_ids.indexOf(id);
  if (idx >= 0) {
    activeDock.value.account_ids.splice(idx, 1);
    activeDock.value.primary_keys = (activeDock.value.primary_keys || []).filter((k) => k !== id);
  } else {
    activeDock.value.account_ids.push(id);
  }
  dirty.value = true;
}

const capturedCount = computed(() => (draft.value?.slots || []).filter((s) => s.has_rect).length);

async function captureLiveRects() {
  if (!draft.value) return;
  try {
    const res = await apiGet<CapturedRectsResult>("/api/instances/rects");
    const rects = res?.rects || [];
    if (rects.length === 0) {
      toast.info(t("groups.captureEmpty"));
      return;
    }
    if (res.screen_w > 0) draft.value.screen_w = res.screen_w;
    if (res.screen_h > 0) draft.value.screen_h = res.screen_h;
    const byId = new Map(rects.map((r) => [r.account_id, r]));
    for (const slot of draft.value.slots) {
      const r = byId.get(slot.account_id);
      if (r) Object.assign(slot, { has_rect: true, x: r.x, y: r.y, w: r.w, h: r.h, z_order: r.z_order });
    }
    for (const r of rects) {
      if (!draft.value.slots.some((s) => s.account_id === r.account_id)) {
        draft.value.slots.push({
          account_id: r.account_id,
          enabled: true,
          has_rect: true,
          x: r.x,
          y: r.y,
          w: r.w,
          h: r.h,
          z_order: r.z_order
        });
      }
    }
    dirty.value = true;
    toast.success(t("groups.captureOk", { n: rects.length }));
  } catch (err) {
    toast.error((err as Error).message);
  }
}

function clearCapturedRects() {
  if (!draft.value) return;
  for (const s of draft.value.slots) {
    s.has_rect = false;
    s.x = s.y = s.w = s.h = s.z_order = undefined;
  }
  dirty.value = true;
}

async function saveCurrentGroup(): Promise<LaunchGroup | null> {
  if (!draft.value) return null;
  if (!draft.value.slots.some((s) => s.enabled)) {
    toast.error(t("groups.noSlots"));
    return null;
  }
  saving.value = true;
  try {
    const saved = await apiPost<LaunchGroup>("/api/groups", draft.value);
    const idx = groups.value.findIndex((g) => g.id === saved.id);
    if (idx >= 0) groups.value[idx] = saved;
    else groups.value.push(saved);
    selectGroup(saved);
    toast.success(t("groups.savedOk"));
    return saved;
  } catch (err) {
    toast.error((err as Error).message);
    return null;
  } finally {
    saving.value = false;
  }
}

async function deleteCurrentGroup() {
  if (!draft.value) return;
  const id = draft.value.id;
  if (!id) {
    const first = groups.value[0];
    if (first) selectGroup(first);
    else draft.value = null;
    return;
  }
  try {
    await apiDelete(`/api/groups/${encodeURIComponent(id)}`);
    groups.value = groups.value.filter((g) => g.id !== id);
    const next = groups.value[0];
    if (next) selectGroup(next);
    else draft.value = null;
    toast.success(t("groups.deletedOk"));
  } catch (err) {
    toast.error((err as Error).message);
  }
}

async function launchGroup(targetGroup: LaunchGroup) {
  let grp = targetGroup;
  if (draft.value && targetGroup.id === draft.value.id && (dirty.value || !targetGroup.id)) {
    const saved = await saveCurrentGroup();
    if (!saved) return;
    grp = saved;
  }
  if (!grp.id) return;
  launchingId.value = grp.id;
  try {
    const res = await apiPost<LaunchResult>(`/api/groups/${encodeURIComponent(grp.id)}/launch`);
    emit("group-launched", res || {}, grp);
    toast.success(t("groups.launchedOk"));
  } catch (err) {
    toast.error((err as Error).message);
  } finally {
    launchingId.value = "";
  }
}

watch(
  () => [draft.value?.mode, draft.value?.layout_mode, draft.value?.small_window, enabledSlots.value.length] as const,
  async ([mode, layoutMode, smallWin, cnt]) => {
    if (mode !== "free" || cnt <= 0) {
      freePlan.value = null;
      return;
    }
    try {
      freePlan.value = await apiPost<LayoutPlanResult>("/api/layout/plan", {
        mode: layoutMode || "tile",
        count: cnt,
        small_window: Boolean(smallWin)
      });
    } catch {
      freePlan.value = null;
    }
  },
  { immediate: true }
);

const freePreviewRects = computed(() => {
  const captured = enabledSlots.value.filter((s) => s.has_rect && (s.w || 0) > 0 && (s.h || 0) > 0);
  if (captured.length > 0) {
    return [...captured]
      .sort((a, b) => (a.z_order || 0) - (b.z_order || 0))
      .map((s) => ({ x: s.x || 0, y: s.y || 0, w: s.w || 640, h: s.h || 360 }));
  }
  return freePlan.value?.rects || [];
});

async function onCreateGroupShortcut(group: LaunchGroup) {
  if (!group.id || shortcuttingId.value) return;
  shortcuttingId.value = group.id;
  try {
    const res = await createGroupShortcut(group.id);
    toast.success(t("shortcut.createdOk", { name: res.name, path: res.path }));
  } catch (err) {
    toast.error((err as Error).message);
  } finally {
    shortcuttingId.value = "";
  }
}

function modeShortLabel(mode: string): string {
  if (mode === "dock") return t("groups.modeDockShort");
  if (mode === "fullscreen") return t("groups.modeFullscreenShort");
  return t("groups.modeFreeShort");
}

async function syncGroupsFromDiskIfClean() {
  if (dirty.value || saving.value) return;
  try {
    const grpList = await apiGet<LaunchGroup[]>("/api/groups");
    groups.value = grpList || [];
    const target = groups.value.find((g) => g.id === selectedId.value) || groups.value[0];
    if (target) {
      const keepDockIdx = activeDockIdx.value;
      selectGroup(target);
      if (draft.value?.docks?.length) {
        activeDockIdx.value = Math.max(0, Math.min(keepDockIdx, draft.value.docks.length - 1));
      }
    }
  } catch {}
}

function onWindowFocusSync() {
  void syncGroupsFromDiskIfClean();
}

function onVisibilitySync() {
  if (document.visibilityState === "visible") {
    void syncGroupsFromDiskIfClean();
  }
}

onMounted(() => {
  void loadInitial();
  window.addEventListener("focus", onWindowFocusSync);
  document.addEventListener("visibilitychange", onVisibilitySync);
});

onUnmounted(() => {
  window.removeEventListener("focus", onWindowFocusSync);
  document.removeEventListener("visibilitychange", onVisibilitySync);
});
</script>

<template>
  <div class="lg-shell">
    <aside class="lg-list">
      <div class="lg-list-head">
        <span class="lg-list-title"><Layers :size="14" style="color: var(--faint)" /><span>{{ t("groups.title") }}</span></span>
        <button type="button" class="ctrl-btn accent" @click="onNewGroup">
          <Plus :size="13" /><span>{{ t("groups.newGroup") }}</span>
        </button>
      </div>
      <div v-if="groups.length === 0" class="lg-empty-list">{{ t("groups.emptyList") }}</div>
      <div v-else class="lg-cards">
        <div
          v-for="g in groups"
          :key="g.id"
          class="lg-card"
          :class="{ on: draft?.id === g.id }"
          @click="onSelectGroup(g)"
        >
          <div class="lg-card-main">
            <b class="ellipsis">{{ g.name }}</b>
            <div class="lg-card-meta">
              <span class="pill">{{ modeShortLabel(g.mode) }}</span>
              <span>{{ t("groups.accountCount", { n: g.slots.filter((s) => s.enabled).length }) }}</span>
            </div>
          </div>
          <div class="lg-card-acts">
            <button
              type="button"
              class="ico sm"
              :title="t('shortcut.groupBtn')"
              :disabled="busy || shortcuttingId === g.id"
              @click.stop="onCreateGroupShortcut(g)"
            >
              <ExternalLink />
            </button>
            <button
              type="button"
              class="ico sm"
              :title="t('groups.quickLaunch')"
              :disabled="busy || launchingId === g.id"
              @click.stop="launchGroup(g)"
            >
              <Play />
            </button>
          </div>
        </div>
      </div>
    </aside>

    <section class="lg-editor">
      <div v-if="!draft" class="lg-empty-editor">
        <Layers :size="28" style="color: var(--faint)" />
        <p>{{ t("groups.emptySelect") }}</p>
        <button type="button" class="btn primary" @click="onNewGroup">
          <Plus />{{ t("groups.newGroup") }}
        </button>
      </div>

      <template v-else>
        <header class="lg-head">
          <input
            v-model="draft.name"
            class="ctrl-inp lg-name-inp"
            :placeholder="t('groups.namePlaceholder')"
            @input="dirty = true"
          />
          <button type="button" class="ctrl-btn" :class="{ accent: dirty }" :disabled="saving || busy" @click="saveCurrentGroup">
            <span v-if="dirty" class="dirty-dot" />
            <Save :size="14" /><span>{{ t("actions.save") }}</span>
            <span v-if="dirty" class="dirty-badge">{{ t("groups.unsavedBadge") }}</span>
          </button>
          <n-popconfirm :positive-text="t('actions.confirm')" :negative-text="t('actions.cancel')" @positive-click="deleteCurrentGroup">
            <template #trigger>
              <button type="button" class="ctrl-btn danger" :disabled="saving || busy">
                <Trash2 :size="14" /><span>{{ t("actions.delete") }}</span>
              </button>
            </template>
            {{ t("groups.deleteConfirm", { name: draft.name || t("groups.defaultName") }) }}
          </n-popconfirm>
          <button type="button" class="btn primary" :disabled="busy || launchingId === draft.id || !enabledSlots.length" @click="launchGroup(draft)">
            <Play /><span>{{ t("groups.launchOne") }}</span>
          </button>
        </header>

        <div class="card">
          <div class="srow srow-wrap">
            <div class="srow-meta"><div class="srow-title">{{ t("groups.modeLabel") }}</div></div>
            <div class="segs">
              <button type="button" :class="{ on: draft.mode === 'dock' }" @click="setGroupMode('dock')">
                <LayoutPanelTop :size="13" /><span>{{ t("groups.modeDock") }}</span>
              </button>
              <button type="button" :class="{ on: draft.mode === 'free' }" @click="setGroupMode('free')">
                <AppWindow :size="13" /><span>{{ t("groups.modeFree") }}</span>
              </button>
              <button type="button" :class="{ on: draft.mode === 'fullscreen' }" @click="setGroupMode('fullscreen')">
                <Maximize2 :size="13" /><span>{{ t("groups.modeFullscreen") }}</span>
              </button>
            </div>
          </div>
          <div class="lg-switches">
            <label class="lg-sw">
              <input v-model="draft.stop_first" type="checkbox" class="switch" @change="dirty = true" />
              <span>{{ t("groups.stopFirst") }}</span>
            </label>
            <label class="lg-sw">
              <input v-model="draft.auto_wall" type="checkbox" class="switch" @change="dirty = true" />
              <span>{{ t("groups.autoWall") }}</span>
            </label>
            <label class="lg-sw">
              <input v-model="draft.auto_enter" type="checkbox" class="switch" @change="dirty = true" />
              <span>{{ t("groups.autoEnter") }}</span>
            </label>
          </div>
          <div v-if="draft.mode === 'dock'" class="lg-switch-hint">{{ t("groups.autoWallDockHint") }}</div>
        </div>

        <div class="card">
          <div class="srow srow-wrap">
            <div class="srow-meta">
              <div class="srow-title">{{ t("groups.slotsTitle") }}</div>
              <div class="srow-desc">{{ t("groups.slotsHint") }}</div>
            </div>
            <span class="pill">{{ enabledSlots.length }}</span>
          </div>
          <div class="lg-chips-wrap">
            <button
              v-for="acc in accountOptions"
              :key="acc.id"
              type="button"
              class="lg-chip"
              :class="{ on: isAccountSelected(acc.id) }"
              @click="toggleSlotAccount(acc.id)"
            >
              <ChannelIcon :channel="acc.channel" :size="12" />
              <span>{{ acc.label }}</span>
              <small>{{ acc.channel }}</small>
            </button>
          </div>
          <div v-if="draft.slots.length > 0" class="lg-slot-rows">
            <div v-for="(slot, idx) in draft.slots" :key="slot.account_id" class="lg-slot-row">
              <span class="mono lg-idx">{{ idx + 1 }}</span>
              <b class="ellipsis">{{ accountLabel(slot.account_id) }}</b>
              <span class="pill">{{ accountChannel(slot.account_id) }}</span>
              <span v-if="slot.has_rect" class="mono lg-rect-tag">{{ slot.w }}×{{ slot.h }}</span>
              <div class="lg-slot-btns">
                <button
                  v-if="!(draft.mode === 'dock' && activeDock?.preset === 'grid')"
                  type="button"
                  class="ico sm"
                  :class="{ 'star-on': isPrimarySlot(slot.account_id) }"
                  :title="t('groups.setPrimary')"
                  @click="togglePrimarySlot(slot.account_id)"
                >
                  <Star :fill="isPrimarySlot(slot.account_id) ? 'currentColor' : 'none'" />
                </button>
                <button type="button" class="ico sm" :disabled="idx === 0" :title="t('groups.moveUp')" @click="moveSlot(idx, -1)">
                  <ChevronUp />
                </button>
                <button type="button" class="ico sm" :disabled="idx === draft.slots.length - 1" :title="t('groups.moveDown')" @click="moveSlot(idx, 1)">
                  <ChevronDown />
                </button>
              </div>
            </div>
          </div>
        </div>

        <template v-if="draft.mode === 'dock'">
          <div class="lg-dock-tabs">
            <div
              v-for="(dock, idx) in draft.docks || []"
              :key="dock.id"
              class="lg-dock-tab"
              :class="{ on: activeDockIdx === idx }"
              @click="activeDockIdx = idx"
            >
              <span>{{ dock.name || t("groups.containerDefaultName", { n: idx + 1 }) }}</span>
              <button v-if="(draft.docks?.length || 0) > 1" type="button" class="lg-tab-x" @click.stop="removeDockContainer(idx)">
                <X :size="12" />
              </button>
            </div>
            <button type="button" class="ctrl-btn" @click="addDockContainer">
              <Plus :size="13" /><span>{{ t("groups.addContainer") }}</span>
            </button>
          </div>

          <div v-if="activeDock" class="card">
            <div class="srow srow-wrap">
              <div class="srow-meta"><div class="srow-title">{{ t("groups.containerName") }}</div></div>
              <div class="srow-ctrl" style="min-width: 220px">
                <input v-model="activeDock.name" class="ctrl-inp" @input="dirty = true" />
              </div>
            </div>
            <div class="srow srow-wrap">
              <div class="srow-meta"><div class="srow-title">{{ t("groups.targetMonitor") }}</div></div>
              <div class="segs">
                <button type="button" :class="{ on: activeDock.monitor === 'primary' }" @click="setDockMonitor('primary')">{{ t("groups.monitorPrimary") }}</button>
                <button v-if="monitors.length > 1" type="button" :class="{ on: activeDock.monitor === 'secondary' }" @click="setDockMonitor('secondary')">{{ t("groups.monitorSecondary") }}</button>
                <button type="button" :class="{ on: activeDock.monitor === 'custom' }" @click="setDockMonitor('custom')">{{ t("groups.monitorCustom") }}</button>
              </div>
            </div>
            <div class="srow srow-wrap">
              <div class="srow-meta">
                <div class="srow-title">
                  <span>{{ t("groups.presetLabel") }}</span>
                  <span v-if="activeDock.preset === 'custom'" class="pill ok" style="margin-left: 6px">{{ t("groups.presetCustom") }}</span>
                </div>
                <div class="srow-desc">
                  {{ activeDock.preset === "custom" ? t("groups.presetCustomActiveHint") : t("groups.presetCustomHint") }}
                </div>
              </div>
              <div class="segs">
                <button
                  v-for="p in (['grid', 'auto', 'top', 'right', 'dual'] as const)"
                  :key="p"
                  type="button"
                  :class="{ on: activeDock.preset === p }"
                  @click="setDockPreset(p)"
                >
                  {{ t(`groups.preset${p.charAt(0).toUpperCase() + p.slice(1)}`) }}
                </button>
              </div>
            </div>
            <div class="srow">
              <div class="srow-meta"><div class="srow-title">{{ t("groups.autoSwapFocus") }}</div></div>
              <input v-model="activeDock.auto_swap_focus" type="checkbox" class="switch" @change="dirty = true" />
            </div>
            <div class="srow srow-wrap">
              <div class="srow-meta"><div class="srow-title">{{ t("groups.assignedAccounts") }}</div></div>
              <div class="lg-chips-inline">
                <button
                  v-for="slot in enabledSlots"
                  :key="slot.account_id"
                  type="button"
                  class="lg-chip sm"
                  :class="{ on: activeDock.account_ids.includes(slot.account_id) }"
                  @click="toggleDockAccount(slot.account_id)"
                >
                  {{ accountLabel(slot.account_id) }}
                </button>
              </div>
            </div>
          </div>

          <MultiMonitorCanvas
            :monitors="monitors"
            :docks="draft.docks || []"
            :active-dock-idx="activeDockIdx"
            :label-for-account="accountLabel"
            @select-dock="(idx) => (activeDockIdx = idx)"
            @update-dock-rect="onUpdateDockRect"
            @refresh-monitors="refreshMonitors"
          />
        </template>

        <template v-else-if="draft.mode === 'free'">
          <div class="card">
            <div class="srow srow-wrap">
              <div class="srow-meta"><div class="srow-title">{{ t("groups.freeLayoutTitle") }}</div></div>
              <div class="segs">
                <button type="button" :class="{ on: draft.layout_mode === 'tile' }" @click="draft.layout_mode = 'tile'; dirty = true">
                  <LayoutGrid :size="13" /><span>{{ t("layoutModes.tile") }}</span>
                </button>
                <button type="button" :class="{ on: draft.layout_mode === 'focus' }" @click="draft.layout_mode = 'focus'; dirty = true">
                  <PanelLeft :size="13" /><span>{{ t("layoutModes.focus") }}</span>
                </button>
                <button type="button" :class="{ on: draft.layout_mode === 'cascade' }" @click="draft.layout_mode = 'cascade'; dirty = true">
                  <Layers :size="13" /><span>{{ t("layoutModes.cascade") }}</span>
                </button>
              </div>
            </div>
            <div class="srow">
              <div class="srow-meta"><div class="srow-title">{{ t("actions.smallWindowToggle") }}</div></div>
              <input v-model="draft.small_window" type="checkbox" class="switch" @change="dirty = true" />
            </div>
            <div class="srow srow-wrap">
              <div class="srow-meta">
                <div class="srow-title">
                  <Monitor :size="14" style="color: var(--acc)" />
                  <span>{{ t("groups.captureRects") }}</span>
                  <span v-if="capturedCount > 0" class="pill ok">{{ t("groups.capturedBadge", { n: capturedCount }) }}</span>
                </div>
              </div>
              <div class="srow-ctrl">
                <button type="button" class="ctrl-btn accent" @click="captureLiveRects">
                  <Crosshair :size="13" /><span>{{ t("groups.captureRects") }}</span>
                </button>
                <button v-if="capturedCount > 0" type="button" class="ctrl-btn" @click="clearCapturedRects">
                  {{ t("groups.clearCapture") }}
                </button>
              </div>
            </div>
            <div class="lg-free-preview">
              <LayoutMiniThumb
                :work-area="freePlan?.work_area || { x: 0, y: 0, w: draft.screen_w || 1920, h: draft.screen_h || 1040 }"
                :rects="freePreviewRects"
                :count="enabledSlots.length"
              />
            </div>
          </div>
        </template>
      </template>
    </section>
  </div>
</template>

<style scoped>
.lg-shell { display: flex; gap: 22px; align-items: flex-start; min-height: 100%; }
.lg-list {
  flex: none; width: 220px; position: sticky; top: 0;
  display: flex; flex-direction: column; gap: 10px;
  padding: 12px; border-radius: 12px; border: 1px solid var(--line); background: var(--s1);
}
.lg-list-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; font-size: 12px; color: var(--dim); }
.lg-list-title { display: inline-flex; align-items: center; gap: 6px; }
.lg-list-head .ctrl-btn { height: 26px; padding: 0 8px; font-size: 11.5px; }
.segs button { display: inline-flex; align-items: center; gap: 5px; }
.lg-empty-list { padding: 24px 8px; text-align: center; font-size: 12px; color: var(--faint); }
.lg-cards { display: flex; flex-direction: column; gap: 6px; }
.lg-card {
  position: relative; display: flex; align-items: center; gap: 8px; padding: 9px 10px;
  border: 1px solid var(--line); border-radius: 9px; background: rgba(255, 255, 255, 0.02);
  cursor: pointer; transition: border-color 0.14s ease, background-color 0.14s ease;
}
.lg-card:hover { background: rgba(255, 255, 255, 0.045); }
.lg-card.on { border-color: color-mix(in srgb, var(--acc) 55%, transparent); background: var(--s2); }
.lg-card-main { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 4px; }
.lg-card-main b { font-size: 12.5px; font-weight: 600; }
.lg-card-meta { display: flex; align-items: center; gap: 6px; font-size: 11px; color: var(--faint); }
.lg-card-acts { display: inline-flex; align-items: center; gap: 2px; flex: none; }
.lg-card-meta .pill { height: 18px; padding: 0 6px; font-size: 10.5px; }

.lg-editor { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 14px; }
.lg-empty-editor {
  display: flex; flex-direction: column; align-items: center; justify-content: center;
  gap: 10px; min-height: 280px; border: 1px dashed var(--line); border-radius: 12px; color: var(--faint);
}
.lg-head { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.lg-name-inp { flex: 1; min-width: 180px; font-size: 14px; font-weight: 600; }
.lg-switches { display: flex; flex-wrap: wrap; gap: 18px; padding: 11px 16px; border-top: 1px solid var(--line); }
.lg-sw { display: inline-flex; align-items: center; gap: 8px; font-size: 12.5px; color: var(--dim); cursor: pointer; }
.lg-switch-hint { padding: 0 16px 11px; margin-top: -4px; font-size: 11.5px; color: var(--faint); }
.dirty-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: #f59e0b;
  box-shadow: 0 0 6px rgba(245, 158, 11, 0.7);
  flex: none;
}
.dirty-badge {
  padding: 0 5px;
  border-radius: 4px;
  background: rgba(245, 158, 11, 0.16);
  color: #fbbf24;
  font-size: 10.5px;
  line-height: 16px;
}

.lg-chips-wrap { display: flex; flex-wrap: wrap; gap: 6px; padding: 0 16px 12px; }
.lg-chips-inline { display: flex; flex-wrap: wrap; gap: 6px; }
.lg-chip {
  display: inline-flex; align-items: center; gap: 6px; height: 28px; padding: 0 10px;
  border: 1px solid var(--line); border-radius: 7px; background: rgba(255, 255, 255, 0.025);
  color: var(--dim); font: inherit; font-size: 12px; cursor: pointer;
}
.lg-chip.sm { height: 24px; padding: 0 8px; font-size: 11.5px; }
.lg-chip small { font-size: 10.5px; color: var(--faint); }
.lg-chip.on {
  border-color: color-mix(in srgb, var(--acc) 55%, transparent);
  background: color-mix(in srgb, var(--acc) 15%, transparent); color: var(--acc-text);
}

.lg-slot-rows { border-top: 1px solid var(--line); }
.lg-slot-row { display: flex; align-items: center; gap: 8px; padding: 7px 14px; border-bottom: 1px solid var(--line); font-size: 12.5px; }
.lg-slot-row:last-child { border-bottom: 0; }
.lg-idx { width: 18px; color: var(--faint); text-align: center; }
.lg-slot-row b { flex: 1; min-width: 0; font-weight: 500; }
.lg-rect-tag { color: var(--acc-text); }
.lg-slot-btns { display: inline-flex; align-items: center; gap: 2px; }
.star-on { color: var(--acc); }

.lg-dock-tabs { display: flex; align-items: center; flex-wrap: wrap; gap: 6px; }
.lg-dock-tab {
  display: inline-flex; align-items: center; gap: 6px; height: 30px; padding: 0 10px;
  border: 1px solid var(--line); border-radius: 8px; background: rgba(255, 255, 255, 0.025);
  color: var(--dim); font-size: 12px; cursor: pointer;
}
.lg-dock-tab.on {
  border-color: color-mix(in srgb, var(--acc) 55%, transparent);
  background: color-mix(in srgb, var(--acc) 15%, transparent); color: var(--acc-text);
}
.lg-tab-x { display: grid; place-items: center; padding: 0; border: 0; background: transparent; color: inherit; opacity: 0.7; cursor: pointer; }
.lg-tab-x:hover { opacity: 1; }
.lg-free-preview { padding: 14px 16px; border-top: 1px solid var(--line); }
</style>
