// @summary ?mock=1 离线预览 Phase 2 接口模拟（监控墙、多屏显示器、窗口捕获、启动组与停靠容器）
import type {
  Account,
  CapturedRect,
  CapturedRectsResult,
  DockContainer,
  DockPeerSummary,
  DockSavePayload,
  DockSlotInfo,
  DockState,
  LaunchGroup,
  LaunchResult,
  MonitorInfo,
  RunningInstance,
  WallStatus,
  WindowRect
} from "./client";

export interface MockPhase2Context {
  getAccounts: () => Account[];
  getInstances: () => RunningInstance[];
  setInstances: (next: RunningInstance[]) => void;
  computeRects: (mode: string, count: number, smallWindow: boolean) => WindowRect[];
  createInstance: (id: string) => RunningInstance;
}

let mockWallOpen = false;
let mockPeerDocks: DockPeerSummary[] = [];

const mockMonitors: MonitorInfo[] = [
  {
    index: 0,
    primary: true,
    work_area: { x: 0, y: 0, w: 1920, h: 1040 },
    bounds: { x: 0, y: 0, w: 1920, h: 1080 }
  },
  {
    index: 1,
    primary: false,
    work_area: { x: 1920, y: 0, w: 1920, h: 1040 },
    bounds: { x: 1920, y: 0, w: 1920, h: 1080 }
  }
];

let mockGroups: LaunchGroup[] = [
  {
    id: "grp-demo-dock",
    name: "日常三开容器组",
    mode: "dock",
    layout_mode: "tile",
    small_window: true,
    stop_first: false,
    auto_wall: true,
    auto_enter: true,
    screen_w: 1920,
    screen_h: 1040,
    slots: [
      { account_id: "acc-huawei-1", enabled: true },
      { account_id: "acc-nintendo-3", enabled: true },
      { account_id: "acc-google-session", enabled: true }
    ],
    docks: [
      {
        id: "dock-main",
        name: "主控容器",
        monitor: "primary",
        x: 0,
        y: 0,
        w: 1920,
        h: 1040,
        preset: "auto",
        auto_swap_focus: true,
        primary_keys: ["acc-huawei-1"],
        account_ids: ["acc-huawei-1", "acc-nintendo-3", "acc-google-session"],
        layout_json: ""
      }
    ],
    created_at: "2026-12-26 20:00:00",
    updated_at: "2026-12-27 01:00:00"
  },
  {
    id: "grp-demo-free",
    name: "双人跑图自由窗",
    mode: "free",
    layout_mode: "focus",
    small_window: false,
    stop_first: true,
    auto_wall: false,
    auto_enter: true,
    screen_w: 1920,
    screen_h: 1040,
    slots: [
      { account_id: "steam-current", enabled: true },
      { account_id: "acc-huawei-1", enabled: true }
    ],
    created_at: "2026-12-26 21:30:00",
    updated_at: "2026-12-27 00:45:00"
  }
];

function nowStr(): string {
  return new Date().toISOString().slice(0, 19).replace("T", " ");
}

function cloneGroup(g: LaunchGroup): LaunchGroup {
  return {
    ...g,
    slots: (g.slots || []).map((s) => ({ ...s })),
    docks: g.docks
      ? g.docks.map((d) => ({
          ...d,
          primary_keys: d.primary_keys ? [...d.primary_keys] : [],
          account_ids: [...(d.account_ids || [])]
        }))
      : undefined
  };
}

function normalizeGroup(input: LaunchGroup): LaunchGroup {
  const now = nowStr();
  const existing = mockGroups.find((g) => g.id === input.id);
  const id = input.id?.trim() || `grp-${Math.random().toString(36).slice(2, 8)}`;
  const docks: DockContainer[] | undefined = input.docks?.map((d, idx) => ({
    id: d.id?.trim() || `dock-${Math.random().toString(36).slice(2, 8)}`,
    name: d.name?.trim() || `容器 ${idx + 1}`,
    monitor: d.monitor || "primary",
    x: d.x ?? 0,
    y: d.y ?? 0,
    w: d.w ?? 1920,
    h: d.h ?? 1040,
    preset: d.preset || "grid",
    auto_swap_focus: Boolean(d.auto_swap_focus),
    primary_keys: [...(d.primary_keys || [])],
    account_ids: [...(d.account_ids || [])],
    layout_json: d.layout_json || ""
  }));

  return {
    ...input,
    id,
    name: input.name?.trim() || "未命名启动组",
    mode: input.mode || (docks?.length ? "dock" : "free"),
    layout_mode: input.layout_mode || "tile",
    slots: (input.slots || []).map((s) => ({ ...s })),
    docks,
    created_at: existing?.created_at || input.created_at || now,
    updated_at: now
  };
}

function buildMockDockState(dockId: string, ctx: MockPhase2Context): DockState {
  const accounts = ctx.getAccounts();
  const instances = ctx.getInstances();
  const instMap = new Map(instances.map((i) => [i.instance_id, i]));
  const accMap = new Map(accounts.map((a) => [a.id, a]));

  let foundGroup: LaunchGroup | undefined;
  let foundDock: DockContainer | undefined;
  for (const g of mockGroups) {
    const d = (g.docks || []).find((item) => item.id === dockId);
    if (d) {
      foundGroup = g;
      foundDock = d;
      break;
    }
  }
  if (!foundDock && (dockId === "" || dockId === "dock-1")) {
    foundGroup = mockGroups[0];
    foundDock = mockGroups[0]?.docks?.[0];
  }

  const fallbackIds = ["acc-huawei-1", "acc-nintendo-3", "acc-google-session", "steam-current"];
  const dock: DockContainer = foundDock || {
    id: dockId || "dock-main",
    name: "主控容器",
    monitor: "primary",
    preset: "auto",
    auto_swap_focus: true,
    primary_keys: ["acc-huawei-1"],
    account_ids: fallbackIds,
    layout_json: ""
  };

  const keys = dock.account_ids.length > 0 ? dock.account_ids : fallbackIds;
  const primarySet = new Set(dock.primary_keys || []);
  const slots: DockSlotInfo[] = keys.map((accId, idx) => {
    const acc = accMap.get(accId);
    const inst = instMap.get(accId);
    const isSteam = accId === "steam-current";
    return {
      key: accId,
      account_id: accId,
      label: isSteam ? "当前 Steam 账号" : acc?.label || inst?.label || accId,
      channel: isSteam ? "Steam" : acc?.channel || inst?.channel || "Huawei",
      pid: inst?.pid || 14200 + idx * 111,
      hwnd: 0x100200 + idx * 0x100,
      status: inst?.status || "connected",
      primary: primarySet.has(accId) || (primarySet.size === 0 && idx === 0)
    };
  });

  const activeDockId = dock.id || dockId || "dock-main";
  const otherDocks = mockPeerDocks
    .filter((p) => p.dock_id !== activeDockId)
    .map((p) => ({ ...p }));

  return {
    group_id: foundGroup?.id || "grp-demo-dock",
    group_name: foundGroup?.name || "日常三开容器组",
    dock_id: dock.id,
    name: dock.name,
    preset: dock.preset || "auto",
    auto_swap_focus: Boolean(dock.auto_swap_focus),
    primary_keys: [...(dock.primary_keys || [])],
    layout_json: dock.layout_json || "",
    is_origin: activeDockId === "dock-main",
    origin_name: foundDock?.name || "主控容器",
    merge_hint: "",
    other_docks: otherDocks,
    slots
  };
}

export function handleMockPhase2Request(
  method: string,
  pathWithQuery: string,
  body: unknown,
  ctx: MockPhase2Context
): { handled: boolean; data?: unknown } {
  const [path, queryStr] = pathWithQuery.split("?");
  const query = new URLSearchParams(queryStr || "");

  if (path === "/api/wall/status" && method === "GET") {
    return {
      handled: true,
      data: { open: mockWallOpen, count: ctx.getInstances().length } satisfies WallStatus
    };
  }
  if (path === "/api/wall/toggle" && method === "POST") {
    const req = (body || {}) as { open?: boolean };
    mockWallOpen = typeof req.open === "boolean" ? req.open : !mockWallOpen;
    return {
      handled: true,
      data: { open: mockWallOpen, count: ctx.getInstances().length } satisfies WallStatus
    };
  }

  if (path === "/api/monitors" && method === "GET") {
    return { handled: true, data: mockMonitors.map((m) => ({ ...m, work_area: { ...m.work_area }, bounds: { ...m.bounds } })) };
  }

  if (path === "/api/instances/rects" && method === "GET") {
    const insts = ctx.getInstances();
    const layoutRects = ctx.computeRects("tile", Math.max(1, insts.length), true);
    const rects: CapturedRect[] = insts.map((inst, idx) => {
      const r = layoutRects[idx] || { x: 80 + idx * 40, y: 60 + idx * 30, w: 960, h: 540 };
      return {
        account_id: inst.instance_id,
        label: inst.label || inst.instance_id,
        hwnd: 0x20000 + idx * 16,
        x: r.x,
        y: r.y,
        w: r.w,
        h: r.h,
        z_order: insts.length - idx
      };
    });
    return {
      handled: true,
      data: { screen_w: 1920, screen_h: 1040, rects } satisfies CapturedRectsResult
    };
  }

  if (path === "/api/groups" && method === "GET") {
    return { handled: true, data: mockGroups.map(cloneGroup) };
  }

  if (path === "/api/groups" && method === "POST") {
    const saved = normalizeGroup((body || {}) as LaunchGroup);
    const idx = mockGroups.findIndex((g) => g.id === saved.id);
    if (idx >= 0) mockGroups[idx] = saved;
    else mockGroups.push(saved);
    return { handled: true, data: cloneGroup(saved) };
  }

  const groupLaunchMatch = path.match(/^\/api\/groups\/([^/]+)\/launch$/);
  if (groupLaunchMatch && method === "POST") {
    const id = decodeURIComponent(groupLaunchMatch[1]);
    const grp = mockGroups.find((g) => g.id === id);
    if (!grp) return { handled: true, data: { instances: [] } satisfies LaunchResult };

    let nextInstances = grp.stop_first ? [] : [...ctx.getInstances()];
    const launched: RunningInstance[] = [];
    for (const slot of grp.slots) {
      if (!slot.enabled) continue;
      if (!nextInstances.some((i) => i.instance_id === slot.account_id)) {
        const inst = ctx.createInstance(slot.account_id);
        nextInstances.push(inst);
        launched.push(inst);
      }
    }
    ctx.setInstances(nextInstances);
    if (grp.auto_wall) mockWallOpen = true;
    return { handled: true, data: { instances: launched } satisfies LaunchResult };
  }

  const dockLayoutMatch = path.match(/^\/api\/groups\/([^/]+)\/docks\/([^/]+)\/layout$/);
  if (dockLayoutMatch && (method === "PUT" || method === "POST")) {
    const groupId = decodeURIComponent(dockLayoutMatch[1]);
    const dockId = decodeURIComponent(dockLayoutMatch[2]);
    const req = (body || {}) as { preset?: string; layout_json?: string };
    const grp = mockGroups.find((g) => g.id === groupId);
    if (grp && grp.docks) {
      const dock = grp.docks.find((d) => d.id === dockId);
      if (dock) {
        if (req.preset) dock.preset = req.preset;
        if (req.layout_json !== undefined) dock.layout_json = req.layout_json;
        grp.updated_at = nowStr();
      }
    }
    return { handled: true, data: grp ? cloneGroup(grp) : undefined };
  }

  const groupItemMatch = path.match(/^\/api\/groups\/([^/]+)$/);
  if (groupItemMatch) {
    const id = decodeURIComponent(groupItemMatch[1]);
    if (method === "GET") {
      const grp = mockGroups.find((g) => g.id === id);
      return { handled: true, data: grp ? cloneGroup(grp) : undefined };
    }
    if (method === "PUT") {
      const saved = normalizeGroup({ ...((body || {}) as LaunchGroup), id });
      const idx = mockGroups.findIndex((g) => g.id === id);
      if (idx >= 0) mockGroups[idx] = saved;
      else mockGroups.push(saved);
      return { handled: true, data: cloneGroup(saved) };
    }
    if (method === "DELETE") {
      mockGroups = mockGroups.filter((g) => g.id !== id);
      return { handled: true, data: undefined };
    }
  }

  if (path === "/api/dock/state" && method === "GET") {
    const dockId =
      query.get("dock_id") ||
      query.get("id") ||
      query.get("dock") ||
      (typeof window !== "undefined" ? new URLSearchParams(window.location.search).get("dock") || "" : "");
    return { handled: true, data: buildMockDockState(dockId, ctx) };
  }

  if (path === "/api/dock/save" && method === "POST") {
    const req = (body || {}) as DockSavePayload & {
      has_rect?: boolean;
      x?: number;
      y?: number;
      w?: number;
      h?: number;
    };
    for (const grp of mockGroups) {
      if (req.group_id && grp.id !== req.group_id) continue;
      const dock = (grp.docks || []).find((d) => d.id === req.dock_id);
      if (dock) {
        dock.preset = req.preset || dock.preset;
        dock.auto_swap_focus = req.auto_swap_focus;
        dock.primary_keys = [...(req.primary_keys || [])];
        dock.layout_json = req.layout_json || "";
        if (req.has_rect && req.w && req.h && req.w >= 320 && req.h >= 240) {
          dock.monitor = "custom";
          dock.x = req.x ?? dock.x;
          dock.y = req.y ?? dock.y;
          dock.w = req.w;
          dock.h = req.h;
        }
        grp.updated_at = nowStr();
        return { handled: true, data: buildMockDockState(dock.id, ctx) };
      }
    }
    return { handled: true, data: { ok: true } };
  }

  if (path === "/api/dock/detach" && method === "POST") {
    const req = (body || {}) as { dock_id?: string; account_id?: string };
    const targetDockId = req.dock_id || "dock-main";
    const accId = req.account_id || "";
    const newDockId = `dock-detach-${Math.random().toString(36).slice(2, 7)}`;
    if (accId) {
      for (const grp of mockGroups) {
        const dock = (grp.docks || []).find((d) => d.id === targetDockId);
        if (dock) {
          dock.account_ids = dock.account_ids.filter((id) => id !== accId);
          dock.primary_keys = (dock.primary_keys || []).filter((id) => id !== accId);
          grp.updated_at = nowStr();
          break;
        }
      }
      const acc = ctx.getAccounts().find((a) => a.id === accId);
      mockPeerDocks.push({
        dock_id: newDockId,
        name: `${acc?.label || accId} 分窗`,
        count: 1
      });
    }
    return { handled: true, data: { dock_id: newDockId, detached: true } };
  }

  if (path === "/api/dock/merge" && method === "POST") {
    const req = (body || {}) as { dock_id?: string; target_dock_id?: string; zone?: string };
    const peerId = req.target_dock_id || "";
    if (peerId) {
      mockPeerDocks = mockPeerDocks.filter((p) => p.dock_id !== peerId);
    }
    return { handled: true, data: { merged: true, target_dock_id: peerId, zone: req.zone || "center" } };
  }

  if (path === "/api/dock/close-game" && method === "POST") {
    const req = (body || {}) as { dock_id?: string; account_id?: string; pid?: number };
    const targetDockId = req.dock_id || "dock-main";
    const accId = req.account_id || "";
    for (const grp of mockGroups) {
      const dock = (grp.docks || []).find((d) => d.id === targetDockId);
      if (dock && accId) {
        dock.account_ids = dock.account_ids.filter((id) => id !== accId);
        dock.primary_keys = (dock.primary_keys || []).filter((id) => id !== accId);
        grp.updated_at = nowStr();
        break;
      }
    }
    const nextInstances = ctx
      .getInstances()
      .filter((inst) => (accId ? inst.instance_id !== accId : true) && (req.pid ? inst.pid !== req.pid : true));
    ctx.setInstances(nextInstances);
    return { handled: true, data: { closed: true, account_id: accId } };
  }

  if (path === "/api/dock/close" && method === "POST") {
    const req = (body || {}) as { dock_id?: string; stop_games?: boolean };
    if (req.stop_games && req.dock_id) {
      for (const grp of mockGroups) {
        const dock = (grp.docks || []).find((d) => d.id === req.dock_id);
        if (dock) {
          const stopSet = new Set(dock.account_ids);
          ctx.setInstances(ctx.getInstances().filter((inst) => !stopSet.has(inst.instance_id)));
          break;
        }
      }
    }
    return { handled: true, data: { closed: true } };
  }

  return { handled: false };
}
