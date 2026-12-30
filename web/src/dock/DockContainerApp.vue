<!-- @summary 轻量级多开停靠容器页（?dock=<id> 挂载：零残影实时画面、编辑布局/拆出/合并、每槽独立控制与原生三键） -->
<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref } from "vue";
import {
  ArrowDownLeft,
  Check,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  ChevronUp,
  Copy,
  Minus,
  RotateCcw,
  Save,
  SlidersHorizontal,
  Square,
  Star,
  X
} from "lucide-vue-next";
import {
  apiGet,
  apiPost,
  type DockSavedLayout,
  type DockSlotInfo,
  type DockState
} from "../api/client";
import { useI18n } from "../i18n";
import { useToast } from "../composables/useToast";
import ToastHost from "../components/ToastHost.vue";
import AppLogo from "../components/AppLogo.vue";
import DockSlotCard from "./DockSlotCard.vue";
import { DOCK_CHROME, DEFAULT_TARGET, isValidPresetId, solvePreset } from "./presetMath";
import {
  cloneDockZones,
  parseSavedLayout,
  reconcileZones,
  shouldRestoreSavedLayout,
  swapPrimaryInZones,
  type DockZones
} from "./savedLayout";

interface DockSlotSyncPayload {
  account_id: string;
  pid: number;
  hwnd: number;
  label: string;
  primary: boolean;
  visible: boolean;
  x: number;
  y: number;
  w: number;
  h: number;
}

interface LayoutBaseline {
  preset: string;
  basePreset: string;
  autoSwapFocus: boolean;
  primaryKeys: string[];
  slotOrder: string[];
  customZones: DockZones | null;
  customCenterCols: number;
  topThickness: number;
  rightThickness: number;
  manualTop: boolean;
  manualRight: boolean;
  topCollapsed: boolean;
  rightCollapsed: boolean;
}

declare global {
  interface Window {
    __dockStartDrag?: () => void;
    __dockMinimize?: () => void;
    __dockMaximize?: () => void;
    __dockToggleMaximize?: () => void;
    __dockGetWindowRect?: () => Promise<{ x: number; y: number; w: number; h: number; maximized?: boolean }>;
    __dockStartResize?: (edge: string) => void;
    __dockSetMotion?: (moving: boolean) => void;
    __dockSetNativeMotion?: (moving: boolean) => void;
    __dockOnDragEnd?: () => void;
    __dockCloseMenus?: () => void;
    __dockOnNativeRestore?: () => void;
    __dockSetCover?: (on: boolean) => void;
    __dockSyncSlots?: (cssW: number, cssH: number, slots: DockSlotSyncPayload[]) => void;
    __dockSyncSlotsAnimated?: (cssW: number, cssH: number, slots: DockSlotSyncPayload[], focusPid: number) => void;
    __dockClose?: () => void;
    __dockCloseWithGames?: () => void;
    __dockFocusGame?: (pid: number) => void;
    __dockFocusSlot?: (pid: number, key: string) => void;
    __dockSetSnapshots?: (map: Record<string, string>) => void;
    __dockOnGameFocused?: (pid: number, byUser: boolean) => void;
  }
}

const { t } = useI18n();
const toast = useToast();

const dockId = new URLSearchParams(window.location.search).get("dock") || "";
const dockState = ref<DockState | null>(null);
const preset = ref<string>("auto");
const basePreset = ref<string>("auto");
const autoSwapFocus = ref(true);
const primaryKeys = ref<string[]>([]);
const slotOrder = ref<string[]>([]);
const customZones = ref<DockZones | null>(null);
const customCenterCols = ref(0);
const topThickness = ref(0);
const rightThickness = ref(0);
const manualTop = ref(false);
const manualRight = ref(false);
const topCollapsed = ref(false);
const rightCollapsed = ref(false);

const editMode = ref(false);
const mergeMenuOpen = ref(false);
const inMotion = ref(false);
const isMaximized = ref(false);
const saving = ref(false);
const actionBusy = ref(false);
const closing = ref(false);
const layoutEdited = ref(false);
const groupDirty = ref(false);
const activePid = ref(0);
const snapshots = ref<Record<string, string>>({});
const baseline = ref<LayoutBaseline | null>(null);

const workspaceRef = ref<HTMLElement | null>(null);
const workspaceSize = ref({ w: window.innerWidth, h: Math.max(200, window.innerHeight - 32) });

const currentDockId = computed(() => dockState.value?.dock_id || dockId);
const isMainDock = computed(() => dockState.value?.is_origin !== false);
const peerDocks = computed(() =>
  (dockState.value?.other_docks || []).filter((p) => p.dock_id && p.dock_id !== currentDockId.value && p.count > 0)
);

const orderedSlots = computed<DockSlotInfo[]>(() => {
  const list = dockState.value?.slots || [];
  if (slotOrder.value.length === 0) return list;
  const byKey = new Map(list.map((s) => [s.account_id, s]));
  const sorted: DockSlotInfo[] = [];
  for (const k of slotOrder.value) {
    const item = byKey.get(k);
    if (item) {
      sorted.push(item);
      byKey.delete(k);
    }
  }
  for (const rest of byKey.values()) sorted.push(rest);
  return sorted;
});

const slotIndexMap = computed(() => {
  const map = new Map<string, number>();
  orderedSlots.value.forEach((s, idx) => map.set(s.account_id, idx));
  return map;
});

const slotMap = computed(() => new Map(orderedSlots.value.map((s) => [s.account_id, s])));

const effectiveBasePreset = computed(() =>
  isValidPresetId(preset.value) ? preset.value : isValidPresetId(basePreset.value) ? basePreset.value : "auto"
);
const isDualMode = computed(() => effectiveBasePreset.value === "dual");

const solved = computed(() => {
  const keys = orderedSlots.value.map((s) => s.account_id);
  return solvePreset(
    effectiveBasePreset.value,
    keys,
    Math.max(320, workspaceSize.value.w),
    Math.max(220, workspaceSize.value.h),
    DOCK_CHROME,
    primaryKeys.value,
    DEFAULT_TARGET
  );
});

const topSlots = computed(() => {
  const keys = customZones.value ? customZones.value.top : solved.value.topKeys;
  return keys.map((k) => slotMap.value.get(k)).filter((s): s is DockSlotInfo => Boolean(s));
});
const rightSlots = computed(() => {
  const keys = customZones.value ? customZones.value.right : solved.value.rightKeys;
  return keys.map((k) => slotMap.value.get(k)).filter((s): s is DockSlotInfo => Boolean(s));
});
const centerSlots = computed(() => {
  const keys = customZones.value ? customZones.value.center : solved.value.centerKeys;
  return keys.map((k) => slotMap.value.get(k)).filter((s): s is DockSlotInfo => Boolean(s));
});
const effectiveCenterCols = computed(() => {
  if (!customZones.value) return solved.value.centerCols;
  const count = Math.max(1, centerSlots.value.length);
  const cols = customCenterCols.value > 0 ? customCenterCols.value : count >= 2 ? 2 : 1;
  return Math.max(1, Math.min(count, cols));
});
const canPromoteSlots = computed(
  () => effectiveBasePreset.value !== "grid" || topSlots.value.length > 0 || rightSlots.value.length > 0
);

const effectiveTopPx = computed(() => {
  if (topSlots.value.length === 0) return 0;
  if (topCollapsed.value) return DOCK_CHROME.stripHead;
  const raw = manualTop.value && topThickness.value > 0 ? topThickness.value : solved.value.top;
  const maxTop = Math.max(120, Math.round(workspaceSize.value.h * 0.48));
  return Math.max(110, Math.min(maxTop, Math.round(raw || 180)));
});

const effectiveRightPx = computed(() => {
  if (rightSlots.value.length === 0) return 0;
  if (rightCollapsed.value) return 28;
  const raw = manualRight.value && rightThickness.value > 0 ? rightThickness.value : solved.value.right;
  const maxRight = Math.max(180, Math.round(workspaceSize.value.w * 0.48));
  return Math.max(160, Math.min(maxRight, Math.round(raw || 260)));
});

function captureBaseline(): LayoutBaseline {
  return {
    preset: preset.value,
    basePreset: basePreset.value,
    autoSwapFocus: autoSwapFocus.value,
    primaryKeys: [...primaryKeys.value],
    slotOrder: [...slotOrder.value],
    customZones: customZones.value ? cloneDockZones(customZones.value) : null,
    customCenterCols: customCenterCols.value,
    topThickness: topThickness.value,
    rightThickness: rightThickness.value,
    manualTop: manualTop.value,
    manualRight: manualRight.value,
    topCollapsed: topCollapsed.value,
    rightCollapsed: rightCollapsed.value
  };
}

/** 冻结当前区域归属为自定义布局，避免后续拖动或缩放窗口被预设引擎重排覆盖。 */
function freezeCustomZones() {
  if (!customZones.value) {
    customZones.value = {
      center: [...solved.value.centerKeys],
      top: [...solved.value.topKeys],
      right: [...solved.value.rightKeys]
    };
    customCenterCols.value = solved.value.centerCols;
  }
}

const dirty = computed(() => {
  const base = baseline.value;
  if (!base) return false;
  return (
    layoutEdited.value ||
    (isMainDock.value && groupDirty.value) ||
    autoSwapFocus.value !== base.autoSwapFocus ||
    topCollapsed.value !== base.topCollapsed ||
    rightCollapsed.value !== base.rightCollapsed ||
    manualTop.value !== base.manualTop ||
    manualRight.value !== base.manualRight ||
    (manualTop.value && Math.round(topThickness.value) !== Math.round(base.topThickness)) ||
    (manualRight.value && Math.round(rightThickness.value) !== Math.round(base.rightThickness))
  );
});

function isPrimary(key: string): boolean {
  if (isDualMode.value) {
    return centerSlots.value.some((s) => s.account_id === key);
  }
  return centerSlots.value[0]?.account_id === key;
}

function slotNumber(key: string): number {
  return slotIndexMap.value.get(key) ?? 0;
}

function snapshotUrl(slot: DockSlotInfo): string {
  const pidKey = slot.pid ? String(slot.pid) : "";
  const raw =
    (pidKey && snapshots.value[pidKey]) ||
    snapshots.value[slot.account_id] ||
    (slot.key ? snapshots.value[slot.key] : "");
  if (!raw) return "";
  return raw.startsWith("data:") ? raw : `data:image/jpeg;base64,${raw}`;
}

function promotePrimary(key: string, markEdited = editMode.value, focusPid?: number) {
  if (!key) return;
  const targetSlot = slotMap.value.get(key);
  const resolvedPid = focusPid ?? targetSlot?.pid ?? 0;
  if (markEdited) {
    freezeCustomZones();
    layoutEdited.value = true;
  }
  if (customZones.value) {
    customZones.value = swapPrimaryInZones(customZones.value, key, isDualMode.value);
    slotOrder.value = [...customZones.value.center, ...customZones.value.top, ...customZones.value.right];
    primaryKeys.value = isDualMode.value
      ? customZones.value.center.slice(0, 2)
      : customZones.value.center.slice(0, 1);
  } else {
    const currentMain = centerSlots.value[0]?.account_id;
    if (currentMain && currentMain !== key && slotOrder.value.length > 0) {
      const nextOrder = [...slotOrder.value];
      const idxNew = nextOrder.indexOf(key);
      const idxOld = nextOrder.indexOf(currentMain);
      if (idxNew >= 0 && idxOld >= 0) {
        [nextOrder[idxNew], nextOrder[idxOld]] = [nextOrder[idxOld], nextOrder[idxNew]];
        slotOrder.value = nextOrder;
      }
    }
    if (isDualMode.value) {
      const keepSecond = centerSlots.value.map((s) => s.account_id).filter((k) => k !== key);
      primaryKeys.value = [key, ...keepSecond].slice(0, 2);
    } else {
      primaryKeys.value = [key];
    }
  }
  void nextTick(() => {
    syncSlotsNow(true, resolvedPid);
    if (markEdited) void syncSecondaryDraft();
  });
}

function onSlotHeaderClick(slot: DockSlotInfo) {
  (document.activeElement as HTMLElement | null)?.blur?.();
  const willSwap = autoSwapFocus.value && !isPrimary(slot.account_id);
  if (slot.pid) {
    activePid.value = slot.pid;
    if (!willSwap) {
      window.__dockFocusGame?.(slot.pid);
    }
  }
  window.__dockFocusSlot?.(slot.pid || 0, slot.key || slot.account_id);
  if (willSwap) {
    promotePrimary(slot.account_id, false, slot.pid || 0);
  }
}

function setMergeMenu(open: boolean) {
  if (mergeMenuOpen.value === open) return;
  mergeMenuOpen.value = open;
  window.__dockSetCover?.(open);
}

function toggleEditMode() {
  editMode.value = !editMode.value;
  if (!editMode.value) {
    setMergeMenu(false);
  }
}

function resetLayout() {
  const base = baseline.value;
  if (!base) return;
  preset.value = base.preset;
  basePreset.value = base.basePreset;
  autoSwapFocus.value = base.autoSwapFocus;
  primaryKeys.value = [...base.primaryKeys];
  slotOrder.value = [...base.slotOrder];
  customZones.value = base.customZones ? cloneDockZones(base.customZones) : null;
  customCenterCols.value = base.customCenterCols;
  topThickness.value = base.topThickness;
  rightThickness.value = base.rightThickness;
  manualTop.value = base.manualTop;
  manualRight.value = base.manualRight;
  topCollapsed.value = base.topCollapsed;
  rightCollapsed.value = base.rightCollapsed;
  layoutEdited.value = false;
  void nextTick(() => syncSlotsNow(true, activePid.value || 0));
  toast.info(t("dock.resetOk"));
}

async function loadState() {
  try {
    const data = await apiGet<DockState>(`/api/dock/state?dock_id=${encodeURIComponent(dockId)}`);
    dockState.value = data;
    autoSwapFocus.value = Boolean(data.auto_swap_focus);
    const remoteIds = (data.slots || []).map((s) => s.account_id);
    const rawPrimary = [...(data.primary_keys || [])];

    // 仅当 preset === "custom" 且保存的 zones 账号集合与本次完全一致时恢复自定义布局；否则平滑回退预设。
    const restored = shouldRestoreSavedLayout(data.preset, data.layout_json, remoteIds);
    if (restored && restored.zones) {
      preset.value = "custom";
      basePreset.value = isValidPresetId(restored.base_preset || "") ? restored.base_preset! : "auto";
      customZones.value = cloneDockZones(restored.zones);
      customCenterCols.value =
        restored.center_cols && restored.center_cols > 0
          ? restored.center_cols
          : restored.zones.center.length >= 2
            ? 2
            : 1;
      topThickness.value = typeof restored.top === "number" && restored.top > 0 ? restored.top : 0;
      rightThickness.value = typeof restored.right === "number" && restored.right > 0 ? restored.right : 0;
      manualTop.value = topThickness.value > 0;
      manualRight.value = rightThickness.value > 0;
      topCollapsed.value = Boolean(restored.top_collapsed);
      rightCollapsed.value = Boolean(restored.right_collapsed);
      slotOrder.value = [...restored.zones.center, ...restored.zones.top, ...restored.zones.right];
      primaryKeys.value = isDualMode.value
        ? restored.zones.center.slice(0, 2)
        : restored.zones.center.slice(0, 1);
    } else {
      const parsed = parseSavedLayout(data.layout_json);
      const fallback = isValidPresetId(data.preset || "")
        ? data.preset!
        : isValidPresetId(parsed?.base_preset || "")
          ? parsed!.base_preset!
          : "auto";
      preset.value = fallback;
      basePreset.value = fallback;
      customZones.value = null;
      customCenterCols.value = 0;
      manualTop.value = false;
      manualRight.value = false;
      topThickness.value = 0;
      rightThickness.value = 0;
      topCollapsed.value = false;
      rightCollapsed.value = false;
      slotOrder.value = remoteIds;
      primaryKeys.value = fallback === "dual" ? rawPrimary.slice(0, 2) : rawPrimary.slice(0, 1);
    }

    layoutEdited.value = false;
    groupDirty.value = Boolean(data.group_dirty);
    baseline.value = captureBaseline();
    await nextTick();
    scheduleSyncSlots();
  } catch (err) {
    toast.error((err as Error).message);
  }
}

function buildCurrentLayoutSnapshot() {
  const curZones: DockZones = customZones.value
    ? cloneDockZones(customZones.value)
    : {
        center: centerSlots.value.map((s) => s.account_id),
        top: topSlots.value.map((s) => s.account_id),
        right: rightSlots.value.map((s) => s.account_id)
      };
  const curCenterCols = effectiveCenterCols.value;
  // 折叠状态下仍保存展开时的栏厚，避免下次展开变成 26px。
  const curTop =
    curZones.top.length > 0
      ? manualTop.value && topThickness.value > 0
        ? Math.round(topThickness.value)
        : Math.round(solved.value.top || effectiveTopPx.value)
      : 0;
  const curRight =
    curZones.right.length > 0
      ? manualRight.value && rightThickness.value > 0
        ? Math.round(rightThickness.value)
        : Math.round(solved.value.right || effectiveRightPx.value)
      : 0;
  const curOrder = [...curZones.center, ...curZones.top, ...curZones.right];
  const curPrimary = isDualMode.value ? curZones.center.slice(0, 2) : curZones.center.slice(0, 1);
  const payloadObj: DockSavedLayout = {
    version: 2,
    preset: "custom",
    base_preset: effectiveBasePreset.value,
    top: curTop,
    right: curRight,
    top_collapsed: topCollapsed.value,
    right_collapsed: rightCollapsed.value,
    center_cols: curCenterCols,
    order: curOrder,
    primary_keys: curPrimary,
    zones: curZones
  };
  return {
    curZones,
    curCenterCols,
    curTop,
    curRight,
    curOrder,
    curPrimary,
    serialized: JSON.stringify(payloadObj)
  };
}

async function readNativeWindowRectPayload() {
  let rectPayload: { has_rect?: boolean; x?: number; y?: number; w?: number; h?: number } = {};
  if (window.__dockGetWindowRect) {
    try {
      const wr = await window.__dockGetWindowRect();
      if (wr && wr.w >= 320 && wr.h >= 240) {
        rectPayload = {
          has_rect: true,
          x: Math.round(wr.x),
          y: Math.round(wr.y),
          w: Math.round(wr.w),
          h: Math.round(wr.h)
        };
      }
    } catch {}
  }
  return rectPayload;
}

/** 分窗/副容器调整布局或位置后，将草稿同步到后端内存，便于在主容器点一次「保存」统一保存全部窗口。 */
async function syncSecondaryDraft() {
  if (!dockState.value || isMainDock.value) return;
  try {
    const snap = buildCurrentLayoutSnapshot();
    const rectPayload = await readNativeWindowRectPayload();
    await apiPost("/api/dock/save", {
      group_id: dockState.value.group_id,
      dock_id: currentDockId.value,
      preset: "custom",
      auto_swap_focus: autoSwapFocus.value,
      primary_keys: snap.curPrimary,
      layout_json: snap.serialized,
      persist: false,
      ...rectPayload
    });
  } catch {}
}

async function saveLayout() {
  if (!dockState.value || !isMainDock.value || saving.value) return;
  saving.value = true;
  try {
    const snap = buildCurrentLayoutSnapshot();
    const rectPayload = await readNativeWindowRectPayload();
    await apiPost("/api/dock/save", {
      group_id: dockState.value.group_id,
      dock_id: currentDockId.value,
      preset: "custom",
      auto_swap_focus: autoSwapFocus.value,
      primary_keys: snap.curPrimary,
      layout_json: snap.serialized,
      persist: true,
      ...rectPayload
    });
    preset.value = "custom";
    customZones.value = snap.curZones;
    customCenterCols.value = snap.curCenterCols;
    slotOrder.value = snap.curOrder;
    primaryKeys.value = snap.curPrimary;
    topThickness.value = snap.curTop;
    rightThickness.value = snap.curRight;
    manualTop.value = snap.curTop > 0;
    manualRight.value = snap.curRight > 0;
    dockState.value = {
      ...dockState.value,
      preset: "custom",
      layout_json: snap.serialized,
      group_dirty: false
    };
    layoutEdited.value = false;
    groupDirty.value = false;
    baseline.value = captureBaseline();
    toast.success(t("dock.savedOk"));
  } catch (err) {
    toast.error((err as Error).message);
  } finally {
    saving.value = false;
  }
}

async function refreshSlotsPreservingLayout() {
  try {
    const data = await apiGet<DockState>(`/api/dock/state?dock_id=${encodeURIComponent(dockId)}`);
    dockState.value = data;
    const nextIds = (data.slots || []).map((s) => s.account_id);
    const validIds = new Set(nextIds);
    if (customZones.value) {
      customZones.value = reconcileZones(customZones.value, nextIds, data.merge_hint);
      slotOrder.value = [...customZones.value.center, ...customZones.value.top, ...customZones.value.right];
      primaryKeys.value = isDualMode.value
        ? customZones.value.center.slice(0, 2)
        : customZones.value.center.slice(0, 1);
    } else {
      slotOrder.value = [
        ...slotOrder.value.filter((id) => validIds.has(id)),
        ...nextIds.filter((id) => !slotOrder.value.includes(id))
      ];
      primaryKeys.value = primaryKeys.value.filter((id) => validIds.has(id));
    }
    await nextTick();
    scheduleSyncSlots();
  } catch {}
}

async function detachSlot(slot: DockSlotInfo) {
  if (actionBusy.value) return;
  actionBusy.value = true;
  setMergeMenu(false);
  try {
    await apiPost("/api/dock/detach", {
      dock_id: currentDockId.value,
      account_id: slot.account_id
    });
    if (dockState.value) {
      const rest = (dockState.value.slots || []).filter((s) => s.account_id !== slot.account_id);
      dockState.value = { ...dockState.value, slots: rest };
      if (customZones.value) {
        customZones.value = reconcileZones(customZones.value, rest.map((s) => s.account_id));
      }
      slotOrder.value = slotOrder.value.filter((id) => id !== slot.account_id);
      primaryKeys.value = primaryKeys.value.filter((id) => id !== slot.account_id);
    }
    layoutEdited.value = true;
    toast.success(t("dock.detachedOk"));
    await refreshSlotsPreservingLayout();
  } catch (err) {
    toast.error((err as Error).message);
  } finally {
    actionBusy.value = false;
  }
}

async function mergeIntoPeer(targetDockId: string, zone: "center" | "top" | "right") {
  if (actionBusy.value) return;
  actionBusy.value = true;
  setMergeMenu(false);
  try {
    await apiPost("/api/dock/merge", {
      source_dock_id: currentDockId.value,
      dock_id: currentDockId.value,
      target_dock_id: targetDockId,
      target_zone: zone
    });
    toast.success(t("dock.mergedOk"));
    await refreshSlotsPreservingLayout();
  } catch (err) {
    toast.error((err as Error).message);
  } finally {
    actionBusy.value = false;
  }
}

async function closeSlotGame(slot: DockSlotInfo) {
  if (actionBusy.value) return;
  actionBusy.value = true;
  setMergeMenu(false);
  try {
    await apiPost("/api/dock/close-game", {
      dock_id: currentDockId.value,
      account_id: slot.account_id,
      pid: slot.pid || 0
    });
    if (dockState.value) {
      const rest = (dockState.value.slots || []).filter((s) => s.account_id !== slot.account_id);
      dockState.value = { ...dockState.value, slots: rest };
      if (customZones.value) {
        customZones.value = reconcileZones(customZones.value, rest.map((s) => s.account_id));
      }
      slotOrder.value = slotOrder.value.filter((id) => id !== slot.account_id);
      primaryKeys.value = primaryKeys.value.filter((id) => id !== slot.account_id);
    }
    toast.success(t("dock.gameClosedOk"));
    await refreshSlotsPreservingLayout();
  } catch (err) {
    toast.error((err as Error).message);
  } finally {
    actionBusy.value = false;
  }
}

function minimizeDock() {
  window.__dockMinimize?.();
}

function toggleMaximizeDock() {
  isMaximized.value = !isMaximized.value;
  layoutEdited.value = true;
  if (typeof window.__dockMaximize === "function") {
    window.__dockMaximize();
  } else {
    window.__dockToggleMaximize?.();
  }
  window.setTimeout(() => {
    scheduleSyncSlots();
    void syncSecondaryDraft();
  }, 60);
}

async function closeDock() {
  if (closing.value) return;
  closing.value = true;
  setMergeMenu(false);
  const accountIds = (dockState.value?.slots || []).map((s) => s.account_id).filter(Boolean);
  const pids = (dockState.value?.slots || []).map((s) => s.pid).filter((p): p is number => typeof p === "number" && p > 0);
  let apiSucceeded = false;
  try {
    await apiPost("/api/dock/close", {
      dock_id: currentDockId.value,
      stop_games: true,
      account_ids: accountIds,
      pids
    });
    apiSucceeded = true;
  } catch {
    // 后端不可达或请求中断时，交给本地宿主兜底终止容器内纳管的游戏进程
  }
  if (!apiSucceeded && typeof window.__dockCloseWithGames === "function") {
    window.__dockCloseWithGames();
    return;
  }
  window.__dockClose?.();
}

function startWindowResize(edge: string, e: MouseEvent) {
  if (e.button !== 0) return;
  e.preventDefault();
  window.getSelection()?.removeAllRanges();
  setMergeMenu(false);
  window.__dockStartResize?.(edge);
}

function onTopbarDown(e: MouseEvent) {
  if (e.button !== 0) return;
  const target = e.target as HTMLElement | null;
  if (target?.closest(".no-drag, button, input, select, .merge-dropdown")) return;
  e.preventDefault();
  window.getSelection()?.removeAllRanges();
  setMergeMenu(false);
  window.__dockStartDrag?.();
}

function onTopbarDblClick(e: MouseEvent) {
  const target = e.target as HTMLElement | null;
  if (target?.closest(".no-drag, button, input, select, .merge-dropdown")) return;
  e.preventDefault();
  window.getSelection()?.removeAllRanges();
  toggleMaximizeDock();
}

// ---- 分隔条拖拽与原生窗口运动零残影联动 ----
let splitCleanup: (() => void) | undefined;
let motionClearTimer: number | undefined;

function scheduleClearSnapshots() {
  if (motionClearTimer) clearTimeout(motionClearTimer);
  motionClearTimer = window.setTimeout(() => {
    if (!inMotion.value) snapshots.value = {};
    motionClearTimer = undefined;
  }, 120);
}

function startSplitterDrag(axis: "top" | "right", ev: MouseEvent) {
  ev.preventDefault();
  splitCleanup?.();
  if (motionClearTimer) {
    clearTimeout(motionClearTimer);
    motionClearTimer = undefined;
  }
  const startCoord = axis === "top" ? ev.clientY : ev.clientX;
  const startSize = axis === "top" ? effectiveTopPx.value : effectiveRightPx.value;
  inMotion.value = true;
  window.__dockSetMotion?.(true);

  const onMove = (me: MouseEvent) => {
    freezeCustomZones();
    layoutEdited.value = true;
    if (axis === "top") {
      const maxTop = Math.max(120, Math.round(workspaceSize.value.h * 0.48));
      topThickness.value = Math.max(110, Math.min(maxTop, startSize + (me.clientY - startCoord)));
      manualTop.value = true;
    } else {
      const maxRight = Math.max(180, Math.round(workspaceSize.value.w * 0.48));
      rightThickness.value = Math.max(160, Math.min(maxRight, startSize - (me.clientX - startCoord)));
      manualRight.value = true;
    }
    scheduleSyncSlots();
  };

  const onUp = () => {
    window.removeEventListener("mousemove", onMove);
    window.removeEventListener("mouseup", onUp);
    window.removeEventListener("blur", onUp);
    inMotion.value = false;
    window.__dockSetMotion?.(false);
    splitCleanup = undefined;
    scheduleSyncSlots();
    scheduleClearSnapshots();
    void syncSecondaryDraft();
  };

  window.addEventListener("mousemove", onMove);
  window.addEventListener("mouseup", onUp);
  window.addEventListener("blur", onUp);
  splitCleanup = onUp;
}

// ---- ResizeObserver 同步槽位矩形（含折叠隐藏槽位，供宿主保持渲染并贴合容器） ----
let syncRaf = 0;
function syncSlotsNow(animated = false, focusPid = 0) {
  if (syncRaf) {
    cancelAnimationFrame(syncRaf);
    syncRaf = 0;
  }
  const els = document.querySelectorAll<HTMLElement>(".slot-viewport[data-slot-pid]");
  const visibleMap = new Map<string, DOMRect>();
  els.forEach((el) => {
    const key = el.dataset.slotKey || "";
    const r = el.getBoundingClientRect();
    if (key && r.width > 0 && r.height > 0) {
      visibleMap.set(key, r);
    }
  });
  const payload: DockSlotSyncPayload[] = orderedSlots.value.map((slot) => {
    const r = visibleMap.get(slot.account_id);
    return {
      account_id: slot.account_id,
      pid: slot.pid || 0,
      hwnd: slot.hwnd || 0,
      label: slot.label || slot.account_id,
      primary: isPrimary(slot.account_id),
      visible: Boolean(r),
      x: r ? Math.round(r.left) : 0,
      y: r ? Math.round(r.top) : 0,
      w: r ? Math.round(r.width) : 0,
      h: r ? Math.round(r.height) : 0
    };
  });
  if (animated && typeof window.__dockSyncSlotsAnimated === "function") {
    window.__dockSyncSlotsAnimated(window.innerWidth, window.innerHeight, payload, focusPid);
    return;
  }
  window.__dockSyncSlots?.(window.innerWidth, window.innerHeight, payload);
}

function scheduleSyncSlots() {
  if (syncRaf) cancelAnimationFrame(syncRaf);
  syncRaf = requestAnimationFrame(() => {
    syncRaf = 0;
    syncSlotsNow();
  });
}

function stateSig(data: DockState): string {
  const slotsSig = (data.slots || [])
    .map((s) => `${s.account_id}:${s.pid || 0}:${s.hwnd || 0}:${s.status || ""}`)
    .join("|");
  const peersSig = (data.other_docks || [])
    .map((p) => `${p.dock_id}:${p.name}:${p.count}`)
    .join("|");
  const primarySig = (data.primary_keys || []).join(",");
  return `${data.name || ""};${Boolean(data.is_origin)};${Boolean(data.group_dirty)};${data.merge_hint || ""};${primarySig};${slotsSig};${peersSig}`;
}

async function pollLiveSlots() {
  try {
    const data = await apiGet<DockState>(`/api/dock/state?dock_id=${encodeURIComponent(dockId)}`);
    if (!dockState.value) {
      dockState.value = data;
      groupDirty.value = Boolean(data.group_dirty);
      slotOrder.value = (data.slots || []).map((s) => s.account_id);
      baseline.value = captureBaseline();
      await nextTick();
      scheduleSyncSlots();
      return;
    }
    groupDirty.value = Boolean(data.group_dirty);
    if (stateSig(dockState.value) !== stateSig(data)) {
      const prevSet = new Set(slotOrder.value);
      const nextIdList = (data.slots || []).map((s) => s.account_id);
      const nextIds = new Set(nextIdList);
      const addedIds = nextIdList.filter((id) => !prevSet.has(id));
      let keptOrder = slotOrder.value.filter((id) => nextIds.has(id));
      let nextPrimary = primaryKeys.value.filter((id) => nextIds.has(id));

      if (customZones.value || (addedIds.length > 0 && data.merge_hint)) {
        if (!customZones.value) freezeCustomZones();
        customZones.value = reconcileZones(customZones.value!, nextIdList, data.merge_hint);
        keptOrder = [...customZones.value.center, ...customZones.value.top, ...customZones.value.right];
        nextPrimary = isDualMode.value
          ? customZones.value.center.slice(0, 2)
          : customZones.value.center.slice(0, 1);
        if (addedIds.length > 0 && data.merge_hint) {
          layoutEdited.value = true;
        }
      } else if (addedIds.length > 0) {
        if (data.merge_hint === "center") {
          const hintPrimary = data.primary_keys?.[0];
          const target = hintPrimary && nextIds.has(hintPrimary) ? hintPrimary : addedIds[0];
          if (target) {
            nextPrimary =
              isDualMode.value
                ? [target, ...nextPrimary.filter((k) => k !== target)].slice(0, 2)
                : [target];
          }
          keptOrder = [...addedIds, ...keptOrder];
        } else if (data.merge_hint === "top") {
          if (nextPrimary.length > 0) {
            const pSet = new Set(nextPrimary);
            const prims = keptOrder.filter((id) => pSet.has(id));
            const rest = keptOrder.filter((id) => !pSet.has(id));
            keptOrder = [...prims, ...addedIds, ...rest];
          } else if (keptOrder.length > 0) {
            keptOrder = [keptOrder[0], ...addedIds, ...keptOrder.slice(1)];
          } else {
            keptOrder = [...addedIds];
          }
        } else {
          keptOrder = [...keptOrder, ...addedIds];
        }
      }

      const wasDirty = dirty.value;
      slotOrder.value = keptOrder;
      primaryKeys.value = nextPrimary;
      dockState.value = {
        ...dockState.value,
        slots: data.slots,
        name: data.name || dockState.value.name,
        is_origin: data.is_origin,
        origin_name: data.origin_name,
        merge_hint: data.merge_hint,
        other_docks: data.other_docks
      };
      if (!wasDirty && baseline.value) {
        baseline.value = {
          ...baseline.value,
          slotOrder: [...keptOrder],
          primaryKeys: [...nextPrimary],
          customZones: customZones.value ? cloneDockZones(customZones.value) : null
        };
      }
      await nextTick();
      scheduleSyncSlots();
    }
  } catch {}
}

function onDocMouseDown(e: MouseEvent) {
  if (!mergeMenuOpen.value) return;
  const target = e.target as HTMLElement | null;
  if (!target?.closest(".merge-wrap")) {
    setMergeMenu(false);
  }
}

function onKeyDown(e: KeyboardEvent) {
  if (e.key === "Escape" && mergeMenuOpen.value) {
    setMergeMenu(false);
  }
}

let resizeObs: ResizeObserver | undefined;
let pollTimer: number | undefined;
function updateWorkspaceRect() {
  if (!workspaceRef.value) return;
  const r = workspaceRef.value.getBoundingClientRect();
  workspaceSize.value = { w: Math.round(r.width), h: Math.round(r.height) };
  scheduleSyncSlots();
}

const resizeEdges = ["n", "s", "w", "e", "nw", "ne", "sw", "se"] as const;

onMounted(() => {
  window.__dockSetSnapshots = (map) => {
    snapshots.value = map ? { ...map } : {};
  };
  window.__dockSetNativeMotion = (moving: boolean) => {
    inMotion.value = Boolean(moving);
    if (motionClearTimer) {
      clearTimeout(motionClearTimer);
      motionClearTimer = undefined;
    }
    if (!moving) {
      scheduleSyncSlots();
      scheduleClearSnapshots();
    }
  };
  window.__dockOnDragEnd = () => {
    layoutEdited.value = true;
    void syncSecondaryDraft();
    if (!inMotion.value) return;
    inMotion.value = false;
    scheduleSyncSlots();
    scheduleClearSnapshots();
  };
  window.__dockCloseMenus = () => {
    mergeMenuOpen.value = false;
  };
  window.__dockOnNativeRestore = () => {
    scheduleSyncSlots();
  };
  window.__dockOnGameFocused = (pid, byUser) => {
    activePid.value = pid || 0;
    if (!pid || !byUser || !autoSwapFocus.value) return;
    const hit = orderedSlots.value.find((s) => s.pid === pid);
    if (hit && !isPrimary(hit.account_id)) {
      promotePrimary(hit.account_id, false, pid);
    }
  };

  if (workspaceRef.value) {
    resizeObs = new ResizeObserver(() => updateWorkspaceRect());
    resizeObs.observe(workspaceRef.value);
  }
  window.addEventListener("resize", updateWorkspaceRect);
  document.addEventListener("mousedown", onDocMouseDown);
  window.addEventListener("keydown", onKeyDown);
  void loadState();
  pollTimer = window.setInterval(() => void pollLiveSlots(), 1200);
});

onUnmounted(() => {
  splitCleanup?.();
  if (motionClearTimer) clearTimeout(motionClearTimer);
  if (syncRaf) cancelAnimationFrame(syncRaf);
  if (pollTimer) clearInterval(pollTimer);
  resizeObs?.disconnect();
  window.removeEventListener("resize", updateWorkspaceRect);
  document.removeEventListener("mousedown", onDocMouseDown);
  window.removeEventListener("keydown", onKeyDown);
  delete window.__dockSetSnapshots;
  delete window.__dockSetNativeMotion;
  delete window.__dockOnDragEnd;
  delete window.__dockCloseMenus;
  delete window.__dockOnNativeRestore;
  delete window.__dockOnGameFocused;
});
</script>

<template>
  <div class="dock-root" :class="{ editing: editMode }">
    <!-- 8 边窗口缩放手柄 -->
    <div
      v-for="edge in resizeEdges"
      :key="edge"
      class="edge-handle"
      :class="`edge-${edge}`"
      @mousedown.stop="startWindowResize(edge, $event)"
    />

    <!-- 32px 暗色可拖动顶栏 -->
    <header class="dock-topbar" @mousedown="onTopbarDown" @dblclick="onTopbarDblClick">
      <div class="tb-left">
        <AppLogo :size="16" variant="badge" />
        <span class="tb-status-dot" :class="{ live: orderedSlots.length > 0 }" />
        <span
          v-if="dockState"
          class="tb-origin-pill"
          :class="dockState.is_origin ? 'main' : 'detached'"
        >
          {{ dockState.is_origin ? t("dock.originMain") : t("dock.originDetached") }}
        </span>
        <span class="tb-title ellipsis">{{ dockState?.name || "Dock Container" }}</span>
        <span class="tb-count mono">{{ t("dock.slotCount", { n: orderedSlots.length }) }}</span>
        <span v-if="inMotion" class="tb-motion-pill">{{ t("dock.adjusting") }}</span>
      </div>

      <div class="tb-actions no-drag">
        <div v-if="peerDocks.length > 0 && (editMode || !dockState?.is_origin)" class="merge-wrap">
          <button
            type="button"
            class="tb-pill"
            :class="{ on: mergeMenuOpen }"
            :disabled="actionBusy"
            @click="setMergeMenu(!mergeMenuOpen)"
          >
            <ArrowDownLeft :size="12" />
            <span>{{ t("dock.mergeInto") }}</span>
            <ChevronDown :size="11" />
          </button>

          <div v-if="mergeMenuOpen" class="merge-dropdown">
            <div v-for="peer in peerDocks" :key="peer.dock_id" class="merge-peer-row">
              <div class="merge-peer-info">
                <span class="merge-peer-name ellipsis">{{ peer.name }}</span>
                <span class="merge-peer-count mono">{{ t("dock.slotCount", { n: peer.count }) }}</span>
              </div>
              <div class="merge-zone-btns">
                <button
                  type="button"
                  class="merge-zone-btn"
                  @click="mergeIntoPeer(peer.dock_id, 'center')"
                >
                  {{ t("dock.mergeZoneMain") }}
                </button>
                <button
                  type="button"
                  class="merge-zone-btn"
                  @click="mergeIntoPeer(peer.dock_id, 'top')"
                >
                  {{ t("dock.mergeZoneTop") }}
                </button>
                <button
                  type="button"
                  class="merge-zone-btn"
                  @click="mergeIntoPeer(peer.dock_id, 'right')"
                >
                  {{ t("dock.mergeZoneRight") }}
                </button>
              </div>
            </div>
          </div>
        </div>

        <template v-if="editMode">
          <button
            type="button"
            class="tb-pill"
            :class="{ on: autoSwapFocus }"
            @click="autoSwapFocus = !autoSwapFocus; layoutEdited = true; syncSecondaryDraft()"
          >
            <Star :size="11" :fill="autoSwapFocus ? 'currentColor' : 'none'" />
            <span>{{ autoSwapFocus ? t("dock.autoSwapOn") : t("dock.autoSwapOff") }}</span>
          </button>

          <button
            type="button"
            class="tb-pill"
            :disabled="!dirty"
            @click="resetLayout"
          >
            <RotateCcw :size="11" />
            <span>{{ t("dock.resetLayout") }}</span>
          </button>
        </template>

        <button
          type="button"
          class="tb-pill"
          :class="{ on: editMode }"
          @click="toggleEditMode"
        >
          <Check v-if="editMode" :size="12" />
          <SlidersHorizontal v-else :size="11" />
          <span>{{ editMode ? t("dock.finishEdit") : t("dock.editLayout") }}</span>
        </button>

        <button
          v-if="isMainDock && (editMode || dirty)"
          type="button"
          class="tb-btn accent"
          :disabled="saving"
          @click="saveLayout"
        >
          <Save :size="12" />
          <span>{{ t("dock.save") }}</span>
          <span v-if="dirty" class="dirty-dot" />
        </button>

        <div class="win-controls">
          <button
            type="button"
            class="win-btn"
            :title="t('dock.minimize')"
            @click="minimizeDock"
          >
            <Minus :size="13" />
          </button>
          <button
            type="button"
            class="win-btn"
            :title="isMaximized ? t('dock.restore') : t('dock.maximize')"
            @click="toggleMaximizeDock"
          >
            <Copy v-if="isMaximized" :size="11" />
            <Square v-else :size="11" />
          </button>
          <button
            type="button"
            class="win-btn win-close"
            :title="t('dock.close')"
            @click="closeDock"
          >
            <X :size="14" />
          </button>
        </div>
      </div>
    </header>

    <!-- 主工作区：顶栏区 + 中部主区 + 右栏区 -->
    <main ref="workspaceRef" class="dock-work">
      <template v-if="orderedSlots.length === 0">
        <div class="dock-empty">{{ t("dock.emptySlots") }}</div>
      </template>

      <template v-else>
        <!-- 顶部副窗区 -->
        <section v-if="topSlots.length > 0" class="zone-top" :style="{ height: `${effectiveTopPx}px` }">
          <div class="zone-head">
            <span>{{ t("dock.topZone") }} ({{ topSlots.length }})</span>
            <button
              type="button"
              class="zone-toggle"
              :title="topCollapsed ? t('dock.expand') : t('dock.collapse')"
              @click="freezeCustomZones(); topCollapsed = !topCollapsed; layoutEdited = true; scheduleSyncSlots(); syncSecondaryDraft()"
            >
              <ChevronDown v-if="topCollapsed" :size="13" />
              <ChevronUp v-else :size="13" />
            </button>
          </div>
          <div
            v-if="!topCollapsed"
            class="zone-top-grid"
            :style="{ gridTemplateColumns: `repeat(${topSlots.length}, minmax(0, 1fr))` }"
          >
            <DockSlotCard
              v-for="(slot, i) in topSlots"
              :key="slot.account_id"
              :slot="slot"
              :index="slotNumber(slot.account_id)"
              zone="top"
              :zone-badge="t('dock.zoneAuxLabel', { n: i + 1 })"
              :edit-mode="editMode"
              :primary="isPrimary(slot.account_id)"
              :active="Boolean(slot.pid && slot.pid === activePid)"
              :can-promote="canPromoteSlots"
              :can-detach="orderedSlots.length > 1"
              :busy="actionBusy"
              :show-snapshot="(inMotion || mergeMenuOpen) && Boolean(snapshotUrl(slot))"
              :snapshot-src="snapshotUrl(slot)"
              @focus="onSlotHeaderClick"
              @promote="(key) => promotePrimary(key, true)"
              @detach="detachSlot"
              @close-game="closeSlotGame"
            />
          </div>
        </section>

        <div
          v-if="topSlots.length > 0 && !topCollapsed"
          class="dock-split-h"
          @mousedown="startSplitterDrag('top', $event)"
        />

        <!-- 中部行：主位区 + 右栏区 -->
        <div class="zone-mid">
          <section
            class="zone-center"
            :style="{ gridTemplateColumns: `repeat(${effectiveCenterCols}, minmax(0, 1fr))` }"
          >
            <DockSlotCard
              v-for="(slot, i) in centerSlots"
              :key="slot.account_id"
              :slot="slot"
              :index="slotNumber(slot.account_id)"
              zone="center"
              :zone-badge="centerSlots.length > 1 ? `${t('dock.zoneMainLabel')} ${i + 1}` : t('dock.zoneMainLabel')"
              :edit-mode="editMode"
              :primary="isPrimary(slot.account_id)"
              :active="Boolean(slot.pid && slot.pid === activePid)"
              :can-promote="canPromoteSlots"
              :can-detach="orderedSlots.length > 1"
              :busy="actionBusy"
              :show-snapshot="(inMotion || mergeMenuOpen) && Boolean(snapshotUrl(slot))"
              :snapshot-src="snapshotUrl(slot)"
              @focus="onSlotHeaderClick"
              @promote="(key) => promotePrimary(key, true)"
              @detach="detachSlot"
              @close-game="closeSlotGame"
            />
          </section>

          <div
            v-if="rightSlots.length > 0 && !rightCollapsed"
            class="dock-split-v"
            @mousedown="startSplitterDrag('right', $event)"
          />

          <aside
            v-if="rightSlots.length > 0"
            class="zone-right"
            :class="{ collapsed: rightCollapsed }"
            :style="{ width: `${effectiveRightPx}px` }"
          >
            <template v-if="rightCollapsed">
              <button
                type="button"
                class="zone-right-rail"
                :title="`${t('dock.expand')} ${t('dock.rightZone')} (${rightSlots.length})`"
                @click="freezeCustomZones(); rightCollapsed = false; layoutEdited = true; scheduleSyncSlots(); syncSecondaryDraft()"
              >
                <ChevronLeft :size="14" />
                <span>{{ rightSlots.length }}</span>
              </button>
            </template>
            <template v-else>
              <div class="zone-head">
                <span>{{ t("dock.rightZone") }} ({{ rightSlots.length }})</span>
                <button
                  type="button"
                  class="zone-toggle"
                  :title="t('dock.collapse')"
                  @click="freezeCustomZones(); rightCollapsed = true; layoutEdited = true; scheduleSyncSlots(); syncSecondaryDraft()"
                >
                  <ChevronRight :size="13" />
                </button>
              </div>
              <div class="zone-right-stack">
                <DockSlotCard
                  v-for="(slot, i) in rightSlots"
                  :key="slot.account_id"
                  :slot="slot"
                  :index="slotNumber(slot.account_id)"
                  zone="right"
                  :zone-badge="t('dock.zoneAuxLabel', { n: topSlots.length + i + 1 })"
                  :edit-mode="editMode"
                  :primary="isPrimary(slot.account_id)"
                  :active="Boolean(slot.pid && slot.pid === activePid)"
                  :can-promote="canPromoteSlots"
                  :can-detach="orderedSlots.length > 1"
                  :busy="actionBusy"
                  :show-snapshot="(inMotion || mergeMenuOpen) && Boolean(snapshotUrl(slot))"
                  :snapshot-src="snapshotUrl(slot)"
                  @focus="onSlotHeaderClick"
                  @promote="(key) => promotePrimary(key, true)"
                  @detach="detachSlot"
                  @close-game="closeSlotGame"
                />
              </div>
            </template>
          </aside>
        </div>
      </template>
    </main>
    <ToastHost />
  </div>
</template>

<style scoped>
.dock-root {
  position: relative;
  display: flex;
  flex-direction: column;
  width: 100%;
  height: 100%;
  background: var(--bg);
  color: var(--tx);
  border: 1px solid var(--line);
  overflow: hidden;
}

.edge-handle { position: absolute; z-index: 40; }
.edge-n { top: 0; left: 8px; right: 8px; height: 4px; cursor: ns-resize; }
.edge-s { bottom: 0; left: 8px; right: 8px; height: 4px; cursor: ns-resize; }
.edge-w { left: 0; top: 8px; bottom: 8px; width: 4px; cursor: ew-resize; }
.edge-e { right: 0; top: 8px; bottom: 8px; width: 4px; cursor: ew-resize; }
.edge-nw { top: 0; left: 0; width: 8px; height: 8px; cursor: nwse-resize; }
.edge-ne { top: 0; right: 0; width: 8px; height: 8px; cursor: nesw-resize; }
.edge-sw { bottom: 0; left: 0; width: 8px; height: 8px; cursor: nesw-resize; }
.edge-se { bottom: 0; right: 0; width: 8px; height: 8px; cursor: nwse-resize; }

.dock-topbar {
  position: relative;
  z-index: 50;
  flex: none;
  height: 32px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 0 2px 0 10px;
  background: #141418;
  border-bottom: 1px solid var(--line);
  user-select: none;
  -webkit-user-select: none;
  cursor: default;
}

.tb-left {
  display: flex;
  align-items: center;
  gap: 7px;
  min-width: 0;
}

.tb-status-dot {
  flex: none;
  width: 7px;
  height: 7px;
  border-radius: 999px;
  background: var(--faint);
}
.tb-status-dot.live {
  background: var(--ok);
  box-shadow: 0 0 0 2px rgba(127, 201, 160, 0.2);
}

.tb-origin-pill {
  flex: none;
  padding: 1px 6px;
  border-radius: 4px;
  font-size: 10.5px;
  font-weight: 600;
  line-height: 1.4;
}
.tb-origin-pill.main {
  background: color-mix(in srgb, var(--acc) 16%, transparent);
  color: var(--acc-text);
  border: 1px solid color-mix(in srgb, var(--acc) 35%, transparent);
}
.tb-origin-pill.detached {
  background: rgba(255, 255, 255, 0.06);
  color: var(--dim);
  border: 1px solid var(--line);
}

.tb-title {
  font-size: 12px;
  font-weight: 600;
  max-width: 220px;
}

.tb-count {
  flex: none;
  padding: 1px 6px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.06);
  color: var(--dim);
  font-size: 10.5px;
}

.tb-motion-pill {
  flex: none;
  padding: 1px 6px;
  border-radius: 999px;
  background: rgba(240, 194, 114, 0.14);
  color: var(--warn);
  border: 1px solid rgba(240, 194, 114, 0.32);
  font-size: 10.5px;
}

.tb-actions {
  flex: none;
  display: flex;
  align-items: center;
  gap: 4px;
}

.tb-pill,
.tb-btn {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  height: 22px;
  padding: 0 8px;
  border: 1px solid transparent;
  border-radius: 6px;
  background: transparent;
  color: var(--dim);
  font: inherit;
  font-size: 11px;
  cursor: pointer;
  white-space: nowrap;
}
.tb-pill:hover:not(:disabled),
.tb-btn:hover:not(:disabled) {
  background: rgba(255, 255, 255, 0.07);
  color: var(--tx);
}
.tb-pill:disabled,
.tb-btn:disabled {
  opacity: 0.42;
  cursor: default;
}
.tb-pill.on {
  border-color: color-mix(in srgb, var(--acc) 45%, transparent);
  background: color-mix(in srgb, var(--acc) 16%, transparent);
  color: var(--acc-text);
}
.tb-btn.accent {
  border-color: color-mix(in srgb, var(--acc) 45%, transparent);
  background: color-mix(in srgb, var(--acc) 16%, transparent);
  color: var(--acc-text);
}

.dirty-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: var(--warn);
}

.merge-wrap {
  position: relative;
}
.merge-dropdown {
  position: absolute;
  top: calc(100% + 5px);
  right: 0;
  min-width: 256px;
  padding: 6px;
  border-radius: 8px;
  background: #18181d;
  border: 1px solid var(--line2);
  box-shadow: 0 12px 28px rgba(0, 0, 0, 0.55);
  z-index: 80;
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.merge-peer-row {
  display: flex;
  flex-direction: column;
  gap: 5px;
  padding: 6px 7px;
  border-radius: 6px;
  background: rgba(255, 255, 255, 0.03);
  border: 1px solid var(--line);
}
.merge-peer-info {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.merge-peer-name {
  font-size: 11.5px;
  font-weight: 600;
  color: var(--tx);
}
.merge-peer-count {
  font-size: 10.5px;
  color: var(--dim);
}
.merge-zone-btns {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 4px;
}
.merge-zone-btn {
  height: 22px;
  border: 1px solid var(--line);
  border-radius: 5px;
  background: rgba(255, 255, 255, 0.04);
  color: var(--dim);
  font: inherit;
  font-size: 10.5px;
  cursor: pointer;
}
.merge-zone-btn:hover {
  border-color: color-mix(in srgb, var(--acc) 50%, transparent);
  background: color-mix(in srgb, var(--acc) 16%, transparent);
  color: var(--acc-text);
}

.win-controls {
  display: flex;
  align-items: center;
  margin-left: 4px;
  padding-left: 4px;
  border-left: 1px solid var(--line);
}
.win-btn {
  display: grid;
  place-items: center;
  width: 30px;
  height: 26px;
  border: 0;
  border-radius: 4px;
  background: transparent;
  color: var(--dim);
  cursor: pointer;
}
.win-btn:hover {
  background: rgba(255, 255, 255, 0.08);
  color: var(--tx);
}
.win-btn.win-close:hover {
  background: rgba(224, 92, 82, 0.85);
  color: #fff;
}

.dock-work {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
  background: #09090a;
}
.dock-empty {
  flex: 1;
  display: grid;
  place-items: center;
  color: var(--faint);
  font-size: 13px;
}

.zone-top {
  flex: none;
  display: flex;
  flex-direction: column;
  min-height: 26px;
  background: var(--s1);
}
.zone-head {
  flex: none;
  height: 26px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0 8px;
  font-size: 11px;
  color: var(--faint);
  border-bottom: 1px solid var(--line);
}
.zone-toggle {
  display: grid;
  place-items: center;
  width: 20px;
  height: 20px;
  border: 0;
  border-radius: 4px;
  background: transparent;
  color: var(--dim);
  cursor: pointer;
}
.zone-toggle:hover {
  background: rgba(255, 255, 255, 0.08);
  color: var(--tx);
}
.zone-top-grid {
  flex: 1;
  min-height: 0;
  display: grid;
  gap: 5px;
  padding: 4px;
}

.dock-split-h {
  position: relative;
  flex: none;
  height: 5px;
  cursor: row-resize;
  background: var(--s2);
  border-top: 1px solid var(--line);
  border-bottom: 1px solid var(--line);
}
.dock-split-v {
  position: relative;
  flex: none;
  width: 5px;
  cursor: col-resize;
  background: var(--s2);
  border-left: 1px solid var(--line);
  border-right: 1px solid var(--line);
}
.dock-split-h::after,
.dock-split-v::after {
  content: "";
  position: absolute;
  top: 50%;
  left: 50%;
  transform: translate(-50%, -50%);
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.22);
  transition: background-color 0.14s ease, width 0.14s ease, height 0.14s ease;
  pointer-events: none;
}
.dock-split-h::after {
  width: 32px;
  height: 2px;
}
.dock-split-v::after {
  width: 2px;
  height: 32px;
}
.dock-root.editing .dock-split-h::after,
.dock-root.editing .dock-split-v::after {
  background: rgba(216, 180, 124, 0.72);
}
.dock-split-h:hover,
.dock-split-v:hover {
  background: color-mix(in srgb, var(--acc) 45%, transparent);
}
.dock-split-h:hover::after {
  width: 44px;
  background: var(--acc);
}
.dock-split-v:hover::after {
  height: 44px;
  background: var(--acc);
}

.zone-mid {
  flex: 1;
  min-height: 0;
  display: flex;
}
.zone-center {
  flex: 1;
  min-width: 0;
  min-height: 0;
  display: grid;
  gap: 5px;
  padding: 5px;
}
.zone-right {
  flex: none;
  display: flex;
  flex-direction: column;
  min-height: 0;
  background: var(--s1);
}
.zone-right-stack {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
  gap: 5px;
  padding: 4px;
}
.zone-right-stack :deep(.slot-card) {
  flex: 1;
  min-height: 0;
}
.zone-right-rail {
  flex: 1;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 6px;
  border: 0;
  background: transparent;
  color: var(--dim);
  font: inherit;
  font-size: 11px;
  cursor: pointer;
}
.zone-right-rail:hover {
  color: var(--acc-text);
  background: rgba(255, 255, 255, 0.04);
}
</style>
