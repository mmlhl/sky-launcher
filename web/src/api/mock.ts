// @summary ?mock=1 离线 UI 预览数据与全链路模拟接口响应（支持 OAuth 首登、多渠道绑定与重复合并）
import type {
  Account,
  AccountPatch,
  AddAccountResult,
  AppConfig,
  ArrangeResult,
  AuthChannelCapability,
  BackupSummary,
  ChannelBinding,
  DuplicateRef,
  FactoryResetResult,
  InstallModeUpdateRequest,
  InstallStatusView,
  LaunchOptions,
  LaunchResult,
  LayoutPlanResult,
  ProtocolAuthStartRequest,
  ProtocolAuthState,
  ProtocolGuardCodeRequest,
  ProvenanceView,
  ReleaseAnnouncement,
  ReleaseCheckResult,
  ReleaseDownloadState,
  ReleaseLatest,
  RunningInstance,
  ShortcutResult,
  StorageStats,
  WindowRect,
  WorkArea
} from "./client";
import { handleMockPhase2Request } from "./mockPhase2";

const mockConfig: AppConfig = {
  game_dir: "C:\\Program Files (x86)\\Steam\\steamapps\\common\\Sky Children of the Light",
  mirror_root: "C:\\SkyMirrors",
  steam_mode: "auto",
  steam_game_lang: "",
  pin_pcores: true,
  auto_enter: true,
  default_quality_mode: "",
  default_quality_fps: 0,
  default_display_mode: "",
  mask_titles: false,
  rail_width: 288,
  locale: "zh-CN",
  oauth_proxy: "",
  auto_failover: true,
  small_window: false,
  small_window_min_w: 320,
  small_window_min_h: 180,
  default_layout_mode: "tile",
  mouse_arbiter: true,
  mouse_arbiter_min: 10,
  idle_power_save: false,
  idle_cpu_cap: 0,
  idle_trim_sec: 0,
  game_valid: true,
  steam_running: true,
  steam_logged_in: true,
  data_dir: "%APPDATA%\\SkyLauncher",
  same_drive_ok: true,
  agreement_accepted: true,
  agreement_version: 1,
  release_ann_seen: 0,
  update_dismissed_build: 0,
  update_pending_build: 0,
  app_version: "0.1.0",
  app_build: 0,
  app_build_raw: "dev",
  app_build_time: "2026-12-27T00:00:00Z",
  is_dev_build: true,
  trusted_repo: "mmlhl/sky-launcher",
  github_url: "https://github.com/mmlhl/sky-launcher/releases/latest"
};

let mockReleaseDownloadState: ReleaseDownloadState = {
  status: "idle",
  downloaded: 0,
  total: 0,
  percent: 0,
  speed_bps: 0
};

let mockWindowZoomed = false;

const mockInstallStatus: InstallStatusView = {
  install_mode: "managed",
  older_action: "",
  newer_action: "",
  current_exe: "C:\\ProgramData\\SkyLauncher\\bin\\sky-launcher.exe",
  managed_path: "C:\\ProgramData\\SkyLauncher\\bin\\sky-launcher.exe",
  is_managed: true,
  managed_exists: true,
  managed_version: "0.1.0",
  managed_build: 0,
  is_dev_build: false,
  in_volatile_dir: false,
  launcher_shortcut_exists: true,
  launcher_shortcut_path: "%USERPROFILE%\\Desktop\\Sky Launcher.lnk",
  launcher_shortcut_target: "C:\\ProgramData\\SkyLauncher\\bin\\sky-launcher.exe",
  launcher_shortcut_stale: false,
  expected_shortcut_target: "C:\\ProgramData\\SkyLauncher\\bin\\sky-launcher.exe"
};

let mockAccounts: Account[] = [
  {
    id: "acc-huawei-1",
    label: "旅人主号",
    channel: "Huawei",
    tgc_uuid: "tgc-uuid-demo-001",
    created_at: "2026-12-20 10:00:00",
    last_login_at: "2026-12-27 01:10:00",
    tags: ["Main", "Daily"],
    session_saved: true,
    token_valid: true,
    token_valid_until: "03:35:10",
    bindings: [
      {
        channel: "Huawei",
        player_id: "hw-player-001",
        alias: "SkyMain",
        last_login_at: "2026-12-27 01:10:00",
        authorized: true,
        session_saved: true,
        token_valid: true,
        token_valid_until: "03:35:10",
        auth_route: "protocol"
      },
      {
        channel: "Google",
        player_id: "gg-player-001",
        alias: "sky.main@gmail.com",
        last_login_at: "2026-12-27 00:50:00",
        authorized: true,
        session_saved: true,
        token_valid: true,
        token_valid_until: "03:20:00",
        auth_route: "web"
      }
    ]
  },
  {
    id: "acc-google-session",
    label: "Google 免密号",
    channel: "Google",
    tgc_uuid: "tgc-uuid-demo-002",
    created_at: "2026-12-21 09:30:00",
    last_login_at: "2026-12-26 18:40:00",
    tags: ["Alt"],
    session_saved: true,
    token_valid: false,
    bindings: [
      {
        channel: "Google",
        player_id: "gg-player-002",
        alias: "sky.alt@gmail.com",
        last_login_at: "2026-12-26 18:40:00",
        authorized: true,
        session_saved: true,
        token_valid: false
      },
      {
        channel: "Huawei",
        player_id: "hw-linked-002",
        alias: "Huawei Cloud User",
        authorized: false,
        session_saved: false,
        token_valid: false
      },
      {
        channel: "Steam",
        player_id: "76561198000000002",
        alias: "Steam Linked",
        authorized: false,
        session_saved: false,
        token_valid: false
      }
    ]
  },
  {
    id: "acc-apple-dup",
    label: "Apple SameAccount",
    channel: "Apple",
    tgc_uuid: "tgc-uuid-demo-001",
    created_at: "2026-12-21 14:20:00",
    tags: ["Alt"],
    last_error: "OAuth session expired",
    session_saved: false,
    token_valid: false,
    bindings: [
      {
        channel: "Apple",
        player_id: "ap-player-001",
        alias: "Apple SameAccount",
        last_error: "OAuth session expired",
        authorized: true,
        session_saved: false,
        token_valid: false
      }
    ]
  },
  {
    id: "acc-nintendo-3",
    label: "Switch Alt",
    channel: "Nintendo",
    created_at: "2026-12-22 09:15:00",
    last_login_at: "2026-12-26 22:00:00",
    tags: ["Daily"],
    quality_mode: "LowPower",
    quality_fps: 30,
    display_mode: "window",
    session_saved: true,
    token_valid: true,
    token_valid_until: "03:10:00",
    bindings: [
      {
        channel: "Nintendo",
        player_id: "ns-player-003",
        alias: "Switch Alt",
        last_login_at: "2026-12-26 22:00:00",
        authorized: true,
        session_saved: true,
        token_valid: true,
        token_valid_until: "03:10:00"
      }
    ]
  }
];

let mockInstances: RunningInstance[] = [
  {
    instance_id: "acc-huawei-1",
    label: "旅人主号",
    channel: "Huawei",
    pid: 14280,
    status: "connected",
    steamclient_loaded: true,
    hook_count: 1,
    hook_cleaned: true,
    used_stub: false,
    started_at: new Date().toISOString()
  }
];

// 计算同 tgc_uuid 重复账号引用，并依据绑定状态同步账号聚合凭证有效期
function withComputedDuplicates(list: Account[]): Account[] {
  const uuidGroups = new Map<string, Account[]>();
  for (const acc of list) {
    if (!acc.tgc_uuid) continue;
    const arr = uuidGroups.get(acc.tgc_uuid) || [];
    arr.push(acc);
    uuidGroups.set(acc.tgc_uuid, arr);
  }

  return list.map((acc) => {
    const bindings: ChannelBinding[] = (acc.bindings || []).map((b) => ({ ...b }));
    const authorizedBindings = bindings.filter((b) => b.authorized);
    const primary = authorizedBindings.find((b) => b.channel === acc.channel) || authorizedBindings[0] || bindings[0];
    const activeValid =
      authorizedBindings.find((b) => b.channel === acc.channel && b.token_valid) ||
      authorizedBindings.find((b) => b.token_valid);

    const token_valid = Boolean(activeValid);
    const session_saved = token_valid || authorizedBindings.some((b) => b.session_saved);
    const token_valid_until = activeValid?.token_valid_until;
    const last_error = token_valid ? "" : primary?.last_error ?? acc.last_error;

    const siblings = acc.tgc_uuid
      ? (uuidGroups.get(acc.tgc_uuid) || []).filter((other) => other.id !== acc.id)
      : [];

    return {
      ...acc,
      tags: acc.tags ? [...acc.tags] : undefined,
      bindings,
      session_saved,
      token_valid,
      token_valid_until,
      last_error,
      duplicates: siblings.length > 0 ? siblings.map((s) => ({ id: s.id, label: s.label })) : undefined
    };
  });
}

function nowTimestamp(): string {
  return new Date().toISOString().slice(0, 19).replace("T", " ");
}

const mockAuthCapabilities: AuthChannelCapability[] = [
  {
    channel: "Steam",
    default_route: "protocol",
    routes: [{ route: "protocol", protocol_kind: "qr", supports_credentials: true, recommended: true, available: true }]
  },
  {
    channel: "Huawei",
    default_route: "protocol",
    routes: [
      { route: "protocol", protocol_kind: "qr", recommended: true, available: true },
      { route: "web", available: true }
    ]
  },
  ...["Google", "Apple", "Facebook", "Nintendo", "Sony", "Twitch"].map(
    (channel): AuthChannelCapability => ({
      channel,
      default_route: "web",
      routes: [{ route: "web", recommended: true, available: true }]
    })
  )
];

interface MockProtocolSession {
  state: ProtocolAuthState;
  polls: number;
  mode: "qr" | "credentials";
}

const mockProtocolSessions = new Map<string, MockProtocolSession>();

function buildMockQrDataUrl(label: string): string {
  const svg = [
    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 180 180" shape-rendering="crispEdges">`,
    `<rect width="180" height="180" fill="#ffffff"/>`,
    `<g fill="#111114">`,
    `<path d="M16 16h44v44H16zM24 24v28h28V24zM32 32h12v12H32z"/>`,
    `<path d="M120 16h44v44h-44zM128 24v28h28V24zM136 32h12v12h-12z"/>`,
    `<path d="M16 120h44v44H16zM24 128v28h28v-28zM32 136h12v12H32z"/>`,
    `<path d="M72 20h10v10H72zM90 20h10v10H90zM72 38h20v10H72zM100 38h10v20h-10z"/>`,
    `<path d="M20 72h18v10H20zM48 72h12v20H48zM72 68h28v12H72zM110 72h18v10h-18zM140 72h22v10h-22z"/>`,
    `<path d="M20 92h10v18H20zM40 98h20v12H40zM74 90h16v18H74zM100 94h22v10h-22zM134 90h12v22h-12zM154 94h10v16h-10z"/>`,
    `<path d="M72 120h12v14H72zM94 120h20v10H94zM122 122h18v14h-18zM148 120h14v22h-14z"/>`,
    `<path d="M74 144h22v18H74zM106 140h16v22h-16zM132 148h30v14h-30z"/>`,
    `</g>`,
    `<text x="90" y="174" text-anchor="middle" font-size="8" fill="#777">${label}</text>`,
    `</svg>`
  ].join("");
  return `data:image/svg+xml;utf8,${encodeURIComponent(svg)}`;
}

function finalizeMockProtocolAuth(s: ProtocolAuthState): { account?: Account; duplicate_of?: DuplicateRef } {
  const now = nowTimestamp();
  if (s.intent === "add") {
    const alias = `${s.channel} QR Player`;
    const created: Account = {
      id: "acc-" + Math.random().toString(36).slice(2, 8),
      label: alias,
      channel: s.channel,
      tgc_uuid: "tgc-uuid-" + Math.random().toString(36).slice(2, 8),
      created_at: now,
      last_login_at: now,
      session_saved: true,
      token_valid: true,
      token_valid_until: "03:55:00",
      bindings: [
        {
          channel: s.channel,
          player_id: `${s.channel.toLowerCase()}-${Math.random().toString(36).slice(2, 7)}`,
          alias,
          last_login_at: now,
          authorized: true,
          session_saved: true,
          token_valid: true,
          token_valid_until: "03:55:00",
          auth_route: "protocol"
        }
      ]
    };
    mockAccounts.push(created);
    const hydrated = withComputedDuplicates(mockAccounts).find((a) => a.id === created.id) || created;
    return { account: hydrated };
  }

  const acc = s.account_id ? mockAccounts.find((a) => a.id === s.account_id) : undefined;
  if (!acc) return {};

  const existing = acc.bindings.find((b) => b.channel === s.channel);
  if (existing) {
    existing.authorized = true;
    existing.session_saved = true;
    existing.token_valid = true;
    existing.token_valid_until = "03:55:00";
    existing.last_error = "";
    existing.last_login_at = now;
    existing.auth_route = "protocol";
  } else {
    acc.bindings.push({
      channel: s.channel,
      player_id: `${s.channel.toLowerCase()}-${Math.random().toString(36).slice(2, 7)}`,
      alias: `${s.channel} QR Player`,
      last_login_at: now,
      authorized: true,
      session_saved: true,
      token_valid: true,
      token_valid_until: "03:55:00",
      auth_route: "protocol"
    });
  }
  acc.session_saved = true;
  acc.token_valid = true;
  acc.token_valid_until = "03:55:00";
  acc.last_error = "";
  acc.last_login_at = now;
  const hydrated = withComputedDuplicates(mockAccounts).find((a) => a.id === acc.id) || acc;
  return { account: hydrated };
}

const ENGINE_MIN_W = 1024;
const ENGINE_MIN_H = 720;
const DEFAULT_SMALL_FLOOR_W = 320;
const DEFAULT_SMALL_FLOOR_H = 180;
const HARD_SMALL_FLOOR_W = 120;
const HARD_SMALL_FLOOR_H = 68;

function canonicalLayoutMode(mode?: string): string {
  const m = (mode || "").trim().toLowerCase();
  switch (m) {
    case "fullscreen":
      return "fullscreen";
    case "focus":
    case "master":
    case "auto":
    case "lshape":
      return "focus";
    case "cascade":
    case "cascade:cols":
    case "cascade:rows":
    case "cascade:dual":
    case "cascade:fan":
      return "cascade";
    case "tile":
    case "grid":
    case "":
      return "tile";
    default:
      return m.startsWith("cascade:") ? "cascade" : "tile";
  }
}

function normalizeLayoutFloor(smallWin: boolean, minW: number, minH: number): [number, number] {
  if (!smallWin) return [ENGINE_MIN_W, ENGINE_MIN_H];
  let w = minW > 0 ? minW : DEFAULT_SMALL_FLOOR_W;
  let h = minH > 0 ? minH : DEFAULT_SMALL_FLOOR_H;
  if (w < HARD_SMALL_FLOOR_W) w = HARD_SMALL_FLOOR_W;
  if (h < HARD_SMALL_FLOOR_H) h = HARD_SMALL_FLOOR_H;
  if (w > ENGINE_MIN_W) w = ENGINE_MIN_W;
  if (h > ENGINE_MIN_H) h = ENGINE_MIN_H;
  return [w, h];
}

function resolveUniformGrid(
  n: number,
  maxCols: number,
  maxRows: number,
  reqCols: number,
  reqRows: number
): [number, number] {
  if (n <= 1) return [1, 1];
  const mc = Math.max(1, maxCols);
  const mr = Math.max(1, maxRows);
  if (reqCols > 0 && reqRows > 0) {
    let cols = Math.max(1, Math.min(reqCols, mc));
    let rows = Math.max(1, Math.min(reqRows, mr));
    while (cols * rows < n && (cols < mc || rows < mr)) {
      if (cols < mc && (cols <= rows || rows >= mr)) cols++;
      else if (rows < mr) rows++;
      else cols++;
    }
    return [cols, rows];
  }
  if (reqCols > 0) {
    let cols = Math.max(1, Math.min(reqCols, mc));
    let rows = Math.ceil(n / cols);
    if (rows > mr) {
      rows = mr;
      cols = Math.min(mc, Math.ceil(n / rows));
    }
    return [Math.max(1, cols), Math.max(1, rows)];
  }
  if (reqRows > 0) {
    let rows = Math.max(1, Math.min(reqRows, mr));
    let cols = Math.ceil(n / rows);
    if (cols > mc) {
      cols = mc;
      rows = Math.min(mr, Math.ceil(n / cols));
    }
    return [Math.max(1, cols), Math.max(1, rows)];
  }

  let cols = Math.ceil(Math.sqrt(n));
  if (cols > mc) cols = mc;
  if (cols < 1) cols = 1;
  let rows = Math.ceil(n / cols);
  if (rows > mr) {
    rows = mr;
    cols = Math.min(mc, Math.ceil(n / rows));
  }
  return [Math.max(1, cols), Math.max(1, rows)];
}

function planTileRects(
  count: number,
  wa: WorkArea,
  maxCols: number,
  maxRows: number,
  reqCols: number,
  reqRows: number,
  minW: number,
  minH: number
): { rects: WindowRect[]; cols: number; rows: number; winW: number; winH: number } {
  const [cols, rows] = resolveUniformGrid(count, maxCols, maxRows, reqCols, reqRows);
  const slotW = Math.max(1, Math.floor(wa.w / cols));
  const slotH = Math.max(1, Math.floor(wa.h / rows));

  let winW = slotW;
  let winH = slotH;
  if (winH * 100 > winW * 78 && rows === 1 && cols >= 2) {
    const capped = Math.max(minH, Math.floor((winW * 10) / 16));
    if (capped < winH) winH = capped;
  }
  winW = Math.max(minW, Math.min(winW, slotW));
  winH = Math.max(minH, Math.min(winH, slotH));

  const offsetX = wa.x + Math.floor((wa.w - cols * winW) / 2);
  const offsetY = wa.y + Math.floor((wa.h - rows * winH) / 2);
  const rects: WindowRect[] = [];
  for (let i = 0; i < count; i++) {
    const c = i % cols;
    const r = Math.floor(i / cols);
    rects.push({ x: offsetX + c * winW, y: offsetY + r * winH, w: winW, h: winH });
  }
  return { rects, cols, rows, winW, winH };
}

function planFocusRects(
  count: number,
  wa: WorkArea,
  minW: number,
  minH: number
): { rects: WindowRect[]; mainW: number; mainH: number; ok: boolean } {
  if (count <= 1) {
    return { rects: [{ x: wa.x, y: wa.y, w: wa.w, h: wa.h }], mainW: wa.w, mainH: wa.h, ok: true };
  }
  if (count === 2) {
    const mainW = Math.floor((wa.w * 62) / 100);
    const auxW = wa.w - mainW;
    if (mainW < minW || auxW < minW) return { rects: [], mainW: 0, mainH: 0, ok: false };
    const h = Math.min(wa.h, Math.max(minH, Math.floor((mainW * 10) / 16)));
    if (h < minH) return { rects: [], mainW: 0, mainH: 0, ok: false };
    const y = wa.y + Math.floor((wa.h - h) / 2);
    return {
      rects: [
        { x: wa.x, y, w: mainW, h },
        { x: wa.x + mainW, y, w: auxW, h }
      ],
      mainW,
      mainH: h,
      ok: true
    };
  }
  if (count === 3 || count === 4) {
    const auxN = count - 1;
    const mainPct = count === 4 ? 66 : 62;
    const mainW = Math.floor((wa.w * mainPct) / 100);
    const auxW = wa.w - mainW;
    const auxH = Math.floor(wa.h / auxN);
    if (mainW < minW || auxW < minW || auxH < minH || wa.h < minH) {
      return { rects: [], mainW: 0, mainH: 0, ok: false };
    }
    const rects: WindowRect[] = [{ x: wa.x, y: wa.y, w: mainW, h: wa.h }];
    for (let i = 0; i < auxN; i++) {
      const y = wa.y + i * auxH;
      const h = i === auxN - 1 ? wa.y + wa.h - y : auxH;
      rects.push({ x: wa.x + mainW, y, w: auxW, h });
    }
    return { rects, mainW, mainH: wa.h, ok: true };
  }
  if (count === 5) {
    const topW = Math.floor(wa.w / 4);
    const topH = Math.max(minH, Math.min(Math.floor((wa.h * 35) / 100), Math.floor((topW * 9) / 16)));
    const mainH = wa.h - topH;
    if (topW < minW || topH < minH || mainH < minH || wa.w < minW) {
      return { rects: [], mainW: 0, mainH: 0, ok: false };
    }
    const mainW = Math.min(wa.w, Math.max(minW, Math.floor((mainH * 16) / 9)));
    const mainX = wa.x + Math.floor((wa.w - mainW) / 2);
    const rects: WindowRect[] = [{ x: mainX, y: wa.y + topH, w: mainW, h: mainH }];
    for (let i = 0; i < 4; i++) {
      const x = wa.x + i * topW;
      const w = i === 3 ? wa.x + wa.w - x : topW;
      rects.push({ x, y: wa.y, w, h: topH });
    }
    return { rects, mainW, mainH, ok: true };
  }

  const auxTotal = count - 1;
  let bestScore = Number.NEGATIVE_INFINITY;
  let bestRects: WindowRect[] = [];
  let bestMainW = 0;
  let bestMainH = 0;

  for (let topK = 2; topK <= auxTotal - 1; topK++) {
    const rightM = auxTotal - topK;
    const topW = Math.floor(wa.w / topK);
    let topH = Math.min(Math.floor((wa.h * 42) / 100), Math.floor((topW * 9) / 16));
    if (topH < minH) topH = minH;
    const midH = wa.h - topH;
    if (midH < minH || topW < minW) continue;
    const rightH = Math.floor(midH / rightM);
    let rightW = Math.min(Math.floor((wa.w * 42) / 100), Math.floor((rightH * 16) / 9));
    if (rightW < minW) rightW = minW;
    const mainW = wa.w - rightW;
    if (rightH < minH || mainW < minW) continue;

    const target = 16 / 9;
    const aTop = topW / topH;
    const aRight = rightW / rightH;
    const aMain = mainW / midH;
    const cost =
      Math.pow(Math.log(aTop / target), 2) * topK +
      Math.pow(Math.log(aRight / target), 2) * rightM +
      Math.pow(Math.log(aMain / target), 2) * 2;
    const minSmallArea = Math.min(topW * topH, rightW * rightH);
    const score = Math.sqrt(minSmallArea * mainW * midH) * Math.exp(-cost * 0.5);
    if (score <= bestScore) continue;
    bestScore = score;
    bestMainW = mainW;
    bestMainH = midH;
    const rects: WindowRect[] = [{ x: wa.x, y: wa.y + topH, w: mainW, h: midH }];
    for (let i = 0; i < topK; i++) {
      const x = wa.x + i * topW;
      const w = i === topK - 1 ? wa.x + wa.w - x : topW;
      rects.push({ x, y: wa.y, w, h: topH });
    }
    for (let j = 0; j < rightM; j++) {
      const y = wa.y + topH + j * rightH;
      const h = j === rightM - 1 ? wa.y + wa.h - y : rightH;
      rects.push({ x: wa.x + mainW, y, w: rightW, h });
    }
    bestRects = rects;
  }

  if (bestRects.length !== count) return { rects: [], mainW: 0, mainH: 0, ok: false };
  return { rects: bestRects, mainW: bestMainW, mainH: bestMainH, ok: true };
}

function planCascadeRects(
  count: number,
  wa: WorkArea,
  smallWin: boolean,
  minW: number,
  minH: number
): { rects: WindowRect[]; winW: number; winH: number } {
  let w = Math.min(wa.w, Math.max(minW, Math.floor((wa.w * (count >= 5 ? 52 : 60)) / 100)));
  let h = Math.min(wa.h, Math.max(minH, Math.floor((w * 9) / 16)));
  if (!smallWin) {
    w = Math.max(w, ENGINE_MIN_W);
    h = Math.max(h, ENGINE_MIN_H);
  }
  w = Math.min(w, wa.w);
  h = Math.min(h, wa.h);

  if (count === 1) {
    return {
      rects: [{ x: wa.x + Math.floor((wa.w - w) / 2), y: wa.y + Math.floor((wa.h - h) / 2), w, h }],
      winW: w,
      winH: h
    };
  }

  const spanX = Math.max(0, wa.w - w);
  const spanY = Math.max(0, wa.h - h);
  let stepX = 48;
  let stepY = 44;
  const maxStepX = Math.floor(spanX / (count - 1));
  const maxStepY = Math.floor(spanY / (count - 1));
  if (maxStepX < stepX) stepX = Math.max(1, maxStepX);
  if (maxStepY < stepY) stepY = Math.max(1, maxStepY);
  if (count >= 5 && maxStepX > stepX) stepX = Math.min(72, maxStepX);

  const totalW = w + stepX * (count - 1);
  const totalH = h + stepY * (count - 1);
  const x0 = wa.x + Math.max(0, Math.floor((wa.w - totalW) / 2));
  const y0 = wa.y + Math.max(0, Math.floor((wa.h - totalH) / 2));

  const rects: WindowRect[] = [];
  for (let i = 0; i < count; i++) {
    rects.push({ x: x0 + i * stepX, y: y0 + i * stepY, w, h });
  }
  return { rects, winW: w, winH: h };
}

function computeMockLayoutPlan(req: {
  mode?: string;
  count?: number;
  cols?: number;
  rows?: number;
  small_window?: boolean;
}): LayoutPlanResult {
  const wa: WorkArea = { x: 0, y: 0, w: 1920, h: 1040 };
  const smallWin = Boolean(req.small_window);
  const requestedMode = canonicalLayoutMode(req.mode);
  const n = Math.max(0, Math.min(256, Math.floor(req.count || 0)));
  if (n <= 0) {
    return {
      work_area: wa,
      mode: requestedMode,
      requested_mode: requestedMode,
      feasible: false,
      small_window: smallWin,
      rects: []
    };
  }

  const [minW, minH] = normalizeLayoutFloor(
    smallWin,
    mockConfig.small_window_min_w || DEFAULT_SMALL_FLOOR_W,
    mockConfig.small_window_min_h || DEFAULT_SMALL_FLOOR_H
  );

  if (requestedMode === "fullscreen") {
    return {
      work_area: wa,
      mode: "fullscreen",
      requested_mode: "fullscreen",
      feasible: true,
      window_w: wa.w,
      window_h: wa.h,
      small_window: smallWin,
      rects: []
    };
  }

  const tileMaxCols = Math.floor(wa.w / minW);
  const tileMaxRows = Math.floor(wa.h / minH);
  const tileCap = tileMaxCols * tileMaxRows;

  if (requestedMode === "tile") {
    if (tileCap > 0 && n <= tileCap) {
      const { rects, cols, rows, winW, winH } = planTileRects(
        n,
        wa,
        tileMaxCols,
        tileMaxRows,
        req.cols || 0,
        req.rows || 0,
        minW,
        minH
      );
      return {
        work_area: wa,
        mode: "tile",
        requested_mode: requestedMode,
        feasible: true,
        cols,
        rows,
        window_w: winW,
        window_h: winH,
        small_window: smallWin,
        rects
      };
    }
    const reason = !smallWin
      ? `未开启突破小窗时，当前屏幕（${wa.w}×${wa.h}）最多并排 ${tileCap} 个 ${minW}×${minH} 窗口，已自动转为阶梯层叠（开启「突破小窗」可等分铺满）`
      : `当前最小尺寸（${minW}×${minH}）下屏幕最多并排 ${tileCap} 个窗口，已自动转为阶梯层叠（可在设置中调小最小宽高）`;
    const { rects, winW, winH } = planCascadeRects(n, wa, smallWin, minW, minH);
    return {
      work_area: wa,
      mode: "cascade",
      requested_mode: requestedMode,
      feasible: false,
      reason,
      window_w: winW,
      window_h: winH,
      small_window: smallWin,
      rects
    };
  }

  if (requestedMode === "focus") {
    const focus = planFocusRects(n, wa, minW, minH);
    if (focus.ok) {
      return {
        work_area: wa,
        mode: "focus",
        requested_mode: requestedMode,
        feasible: true,
        window_w: focus.mainW,
        window_h: focus.mainH,
        small_window: smallWin,
        rects: focus.rects
      };
    }
    const reason = !smallWin
      ? `未开启突破小窗时副窗无法小于 ${minW}×${minH}，已自动转为阶梯层叠（开启「突破小窗」可使用主副排列）`
      : "当前屏幕与最小尺寸下无法排开主副布局，已自动转为阶梯层叠";
    const { rects, winW, winH } = planCascadeRects(n, wa, smallWin, minW, minH);
    return {
      work_area: wa,
      mode: "cascade",
      requested_mode: requestedMode,
      feasible: false,
      reason,
      window_w: winW,
      window_h: winH,
      small_window: smallWin,
      rects
    };
  }

  const { rects, winW, winH } = planCascadeRects(n, wa, smallWin, minW, minH);
  return {
    work_area: wa,
    mode: "cascade",
    requested_mode: requestedMode,
    feasible: true,
    window_w: winW,
    window_h: winH,
    small_window: smallWin,
    rects
  };
}

export function isMockMode(): boolean {
  return typeof window !== "undefined" && new URLSearchParams(window.location.search).get("mock") === "1";
}

export async function handleMockRequest(method: string, path: string, body?: unknown): Promise<unknown> {
  const phase2 = handleMockPhase2Request(method, path, body, {
    getAccounts: () => mockAccounts,
    getInstances: () => mockInstances,
    setInstances: (next) => {
      mockInstances = next;
    },
    computeRects: (mode, count, smallWindow) => computeMockLayoutPlan({ mode, count, small_window: smallWindow }).rects,
    createInstance: (id) => {
      const acc = mockAccounts.find((a) => a.id === id);
      return {
        instance_id: id,
        label: id === "steam-current" ? "Steam" : acc?.label || id,
        channel: id === "steam-current" ? "Steam" : acc?.channel || "Huawei",
        pid: 15000 + Math.floor(Math.random() * 5000),
        status: id === "steam-current" ? "native" : "connected",
        steamclient_loaded: mockConfig.steam_mode !== "stub",
        hook_count: id === "steam-current" ? 0 : 1,
        hook_cleaned: true,
        used_stub: mockConfig.steam_mode === "stub",
        started_at: new Date().toISOString()
      };
    }
  });
  if (phase2.handled) return phase2.data;

  if (path === "/api/health") return { status: "ok" };
  if (path === "/api/tunnel/status") return { provider: "noop", ready: true, detail: "Direct connection" };
  if (path === "/api/config" && method === "GET") return { ...mockConfig };
  if (path === "/api/config" && method === "PUT") {
    Object.assign(mockConfig, body as Partial<AppConfig>);
    return { ...mockConfig };
  }
  if (path === "/api/config/detect-game" && method === "POST") return { ...mockConfig };

  if (path === "/api/accounts" && method === "GET") {
    return withComputedDuplicates(mockAccounts);
  }
  if (path === "/api/accounts" && method === "POST") {
    const req = (body || {}) as { channel: string };
    const now = nowTimestamp();
    const alias = `${req.channel} Player`;
    const dupTarget = req.channel === "Facebook" ? mockAccounts.find((a) => a.tgc_uuid === "tgc-uuid-demo-001") : undefined;
    const created: Account = {
      id: "acc-" + Math.random().toString(36).slice(2, 8),
      label: alias,
      channel: req.channel,
      tgc_uuid: dupTarget ? dupTarget.tgc_uuid : "tgc-uuid-" + Math.random().toString(36).slice(2, 8),
      created_at: now,
      last_login_at: now,
      session_saved: true,
      token_valid: true,
      token_valid_until: "03:55:00",
      bindings: [
        {
          channel: req.channel,
          player_id: `${req.channel.toLowerCase()}-${Math.random().toString(36).slice(2, 7)}`,
          alias,
          last_login_at: now,
          authorized: true,
          session_saved: true,
          token_valid: true,
          token_valid_until: "03:55:00"
        }
      ]
    };
    mockAccounts.push(created);
    const hydrated = withComputedDuplicates(mockAccounts).find((a) => a.id === created.id) || created;
    const duplicate_of: DuplicateRef | undefined = dupTarget ? { id: dupTarget.id, label: dupTarget.label } : undefined;
    return { account: hydrated, duplicate_of } as AddAccountResult;
  }
  if (path === "/api/accounts/reorder" && method === "POST") {
    const { ids } = body as { ids: string[] };
    const map = new Map(mockAccounts.map((a) => [a.id, a]));
    mockAccounts = ids.map((id) => map.get(id)).filter((a): a is Account => Boolean(a));
    return withComputedDuplicates(mockAccounts);
  }
  if (path === "/api/accounts/merge" && method === "POST") {
    const { target_id, source_id } = body as { target_id: string; source_id: string };
    const target = mockAccounts.find((a) => a.id === target_id);
    const source = mockAccounts.find((a) => a.id === source_id);
    if (target && source && target.id !== source.id) {
      const existing = new Map(target.bindings.map((b) => [b.channel, b]));
      for (const b of source.bindings || []) {
        const prev = existing.get(b.channel);
        if (!prev) {
          target.bindings.push({ ...b });
          existing.set(b.channel, b);
        } else if (!prev.authorized && b.authorized) {
          Object.assign(prev, b);
        }
      }
      const mergedTags = Array.from(new Set([...(target.tags || []), ...(source.tags || [])]));
      if (mergedTags.length > 0) target.tags = mergedTags;
      mockAccounts = mockAccounts.filter((a) => a.id !== source_id);
    }
    return target ? withComputedDuplicates(mockAccounts).find((a) => a.id === target.id) : undefined;
  }

  const syncLinksMatch = path.match(/^\/api\/accounts\/([^/]+)\/sync-links$/);
  if (syncLinksMatch && method === "POST") {
    const id = decodeURIComponent(syncLinksMatch[1]);
    const acc = mockAccounts.find((a) => a.id === id);
    if (acc) {
      if (!acc.bindings.some((b) => b.channel === "Sony")) {
        acc.bindings.push({
          channel: "Sony",
          player_id: "psn-linked-demo",
          alias: "PlayStation Linked",
          authorized: false,
          session_saved: false,
          token_valid: false
        });
      }
      return withComputedDuplicates(mockAccounts).find((a) => a.id === id);
    }
    return undefined;
  }

  const bindMatch = path.match(/^\/api\/accounts\/([^/]+)\/bind$/);
  if (bindMatch && method === "POST") {
    const id = decodeURIComponent(bindMatch[1]);
    const { channel } = body as { channel: string };
    const acc = mockAccounts.find((a) => a.id === id);
    if (acc) {
      const now = nowTimestamp();
      const existing = acc.bindings.find((b) => b.channel === channel);
      if (existing) {
        existing.authorized = true;
        existing.session_saved = true;
        existing.token_valid = true;
        existing.token_valid_until = "03:55:00";
        existing.last_error = "";
        existing.last_login_at = now;
      } else {
        acc.bindings.push({
          channel,
          player_id: `${channel.toLowerCase()}-${Math.random().toString(36).slice(2, 7)}`,
          alias: `${channel} Player`,
          last_login_at: now,
          authorized: true,
          session_saved: true,
          token_valid: true,
          token_valid_until: "03:55:00"
        });
      }
      return withComputedDuplicates(mockAccounts).find((a) => a.id === id);
    }
    return undefined;
  }

  const primaryMatch = path.match(/^\/api\/accounts\/([^/]+)\/primary$/);
  if (primaryMatch && method === "PUT") {
    const id = decodeURIComponent(primaryMatch[1]);
    const { channel } = body as { channel: string };
    const acc = mockAccounts.find((a) => a.id === id);
    if (acc && acc.bindings.some((b) => b.channel === channel && b.authorized)) {
      acc.channel = channel;
      return withComputedDuplicates(mockAccounts).find((a) => a.id === id);
    }
    return undefined;
  }

  const unbindMatch = path.match(/^\/api\/accounts\/([^/]+)\/bindings\/([^/]+)$/);
  if (unbindMatch && method === "DELETE") {
    const id = decodeURIComponent(unbindMatch[1]);
    const channel = decodeURIComponent(unbindMatch[2]);
    const acc = mockAccounts.find((a) => a.id === id);
    if (acc && acc.bindings.filter((b) => b.authorized).length > 1) {
      acc.bindings = acc.bindings.filter((b) => b.channel !== channel);
      if (acc.channel === channel) {
        const nextAuth = acc.bindings.find((b) => b.authorized);
        if (nextAuth) acc.channel = nextAuth.channel;
      }
    }
    return acc ? withComputedDuplicates(mockAccounts).find((a) => a.id === id) : undefined;
  }

  const loginMatch = path.match(/^\/api\/accounts\/([^/]+)\/login$/);
  if (loginMatch && method === "POST") {
    const id = decodeURIComponent(loginMatch[1]);
    const req = (body || {}) as { channel?: string; silent?: boolean };
    const acc = mockAccounts.find((a) => a.id === id);
    if (acc) {
      const now = nowTimestamp();
      const targetChannel = req.channel || acc.channel;
      const binding = acc.bindings.find((b) => b.channel === targetChannel) || acc.bindings[0];
      if (binding) {
        binding.authorized = true;
        binding.session_saved = true;
        binding.token_valid = true;
        binding.token_valid_until = "03:55:00";
        binding.last_error = "";
        binding.last_login_at = now;
      }
      acc.session_saved = true;
      acc.token_valid = true;
      acc.token_valid_until = "03:55:00";
      acc.last_error = "";
      acc.last_login_at = now;
    }
    return undefined;
  }

  const accountMatch = path.match(/^\/api\/accounts\/([^/]+)$/);
  if (accountMatch && method === "PATCH") {
    const id = decodeURIComponent(accountMatch[1]);
    const patch = body as AccountPatch;
    const acc = mockAccounts.find((a) => a.id === id);
    if (acc) Object.assign(acc, patch);
    return acc ? withComputedDuplicates(mockAccounts).find((a) => a.id === id) : {};
  }
  if (accountMatch && method === "DELETE") {
    const id = decodeURIComponent(accountMatch[1]);
    mockAccounts = mockAccounts.filter((a) => a.id !== id);
    return undefined;
  }

  if (path === "/api/instances" && method === "GET") return [...mockInstances];
  if (path === "/api/layout/plan" && method === "POST") {
    return computeMockLayoutPlan((body || {}) as {
      mode?: string;
      count?: number;
      cols?: number;
      rows?: number;
      small_window?: boolean;
    });
  }
  if (path === "/api/arrange" && method === "POST") {
    const req = (body || {}) as { mode?: string; small_window?: boolean };
    const mode = req.mode || mockConfig.default_layout_mode || "tile";
    if (mockInstances.length <= 0) {
      return { arranged: 0, mode: canonicalLayoutMode(mode), feasible: true } as ArrangeResult;
    }
    const plan = computeMockLayoutPlan({
      mode,
      count: mockInstances.length,
      small_window: req.small_window
    });
    return {
      arranged: mockInstances.length,
      mode: plan.mode,
      feasible: plan.feasible,
      reason: plan.reason
    } as ArrangeResult;
  }
  if (path === "/api/launch" && method === "POST") {
    const { ids } = (body || {}) as LaunchOptions;
    const launched: RunningInstance[] = [];
    for (const id of ids) {
      if (mockInstances.some((i) => i.instance_id === id)) continue;
      const acc = mockAccounts.find((a) => a.id === id);
      const inst: RunningInstance = {
        instance_id: id,
        label: id === "steam-current" ? "Steam" : acc?.label || id,
        channel: id === "steam-current" ? "Steam" : acc?.channel || "Huawei",
        pid: 15000 + Math.floor(Math.random() * 5000),
        status: id === "steam-current" ? "native" : "connected",
        steamclient_loaded: mockConfig.steam_mode !== "stub",
        hook_count: id === "steam-current" ? 0 : 1,
        hook_cleaned: true,
        used_stub: mockConfig.steam_mode === "stub",
        started_at: new Date().toISOString()
      };
      mockInstances.push(inst);
      launched.push(inst);
    }
    return { instances: launched } as LaunchResult;
  }
  if (path.startsWith("/api/instances/") && path.endsWith("/stop") && method === "POST") {
    const id = path.replace("/api/instances/", "").replace("/stop", "");
    mockInstances = mockInstances.filter((i) => i.instance_id !== id);
    return undefined;
  }
  if (path === "/api/tools/pick-folder" && method === "POST") return { path: mockConfig.game_dir };
  if (path === "/api/tools/open-logs" && method === "POST") return undefined;
  if (path === "/api/tools/clear-cache" && method === "POST") return undefined;

  if (path === "/api/data/export" && method === "POST") {
    const res: BackupSummary = {
      cancelled: false,
      path: "C:\\Users\\Demo\\Desktop\\sky-launcher-backup.sklbak",
      accounts: mockAccounts.length,
      groups: 2,
      tokens: mockAccounts.filter((a) => a.session_saved).length,
      profiles: mockAccounts.length
    };
    return res;
  }
  if (path === "/api/data/import" && method === "POST") {
    const res: BackupSummary = {
      cancelled: false,
      path: "C:\\Users\\Demo\\Desktop\\sky-launcher-backup.sklbak",
      accounts: mockAccounts.length,
      groups: 2,
      tokens: mockAccounts.filter((a) => a.session_saved).length,
      profiles: mockAccounts.length
    };
    return res;
  }
  if (path === "/api/tools/storage" && method === "GET") {
    const stats: StorageStats = {
      mirror_bytes: 1288490188,
      mirror_count: 2,
      cache_bytes: 54525952,
      profiles_bytes: 18874368,
      total_bytes: 1361890508,
      mirror_root: mockConfig.mirror_root,
      data_dir: mockConfig.data_dir
    };
    return stats;
  }
  if (path === "/api/tools/factory-reset" && method === "POST") {
    mockInstances = [];
    mockAccounts = [];
    const res: FactoryResetResult = {
      done: ["instances", "cache", "mirrors", "profiles", "accounts", "groups", "config"]
    };
    return res;
  }
  if (path === "/api/shortcuts/account" && method === "POST") {
    const { account_id } = (body || {}) as { account_id?: string };
    const acc = mockAccounts.find((a) => a.id === account_id);
    const label = acc?.label || account_id || "Account";
    const name = `Sky - ${label}.lnk`;
    const res: ShortcutResult = { path: `C:\\Users\\Demo\\Desktop\\${name}`, name };
    return res;
  }
  if (path === "/api/shortcuts/group" && method === "POST") {
    const { group_id } = (body || {}) as { group_id?: string };
    const name = `Sky Group - ${group_id || "Default"}.lnk`;
    const res: ShortcutResult = { path: `C:\\Users\\Demo\\Desktop\\${name}`, name };
    return res;
  }
  if (path === "/api/shortcuts/launcher" && method === "POST") {
    mockInstallStatus.launcher_shortcut_exists = true;
    mockInstallStatus.launcher_shortcut_path = "C:\\Users\\Demo\\Desktop\\Sky Launcher.lnk";
    mockInstallStatus.launcher_shortcut_target = mockInstallStatus.expected_shortcut_target;
    mockInstallStatus.launcher_shortcut_stale = false;
    const res: ShortcutResult = {
      path: "C:\\Users\\Demo\\Desktop\\Sky Launcher.lnk",
      name: "Sky Launcher.lnk"
    };
    return res;
  }
  if (path === "/api/agreement/accept" && method === "POST") {
    mockConfig.agreement_accepted = true;
    mockConfig.agreement_version = 1;
    return { ...mockConfig };
  }
  if (path === "/api/app/quit" && method === "POST") {
    return undefined;
  }

  const cleanPath = path.split("?")[0];
  if (cleanPath === "/api/install/status" && method === "GET") {
    return { ...mockInstallStatus };
  }
  if (cleanPath === "/api/install/mode" && method === "POST") {
    const req = (body || {}) as InstallModeUpdateRequest;
    if (req.mode !== undefined) {
      mockInstallStatus.install_mode = req.mode;
    }
    if (req.older_action !== undefined) {
      mockInstallStatus.older_action = req.older_action;
    }
    if (req.newer_action !== undefined) {
      mockInstallStatus.newer_action = req.newer_action;
    }
    if (req.reset_remembered) {
      mockInstallStatus.older_action = "";
      mockInstallStatus.newer_action = "";
    }
    if (req.migrate_now) {
      mockInstallStatus.install_mode = "managed";
      mockInstallStatus.managed_exists = true;
      mockInstallStatus.managed_version = mockConfig.app_version || "0.1.0";
      mockInstallStatus.managed_build = mockConfig.app_build || 0;
      if (req.launch_migrated) {
        mockInstallStatus.current_exe = mockInstallStatus.managed_path;
        mockInstallStatus.is_managed = true;
        mockInstallStatus.in_volatile_dir = false;
      }
    }
    if (req.clean_managed) {
      mockInstallStatus.managed_exists = false;
      mockInstallStatus.managed_version = undefined;
      mockInstallStatus.managed_build = undefined;
    }
    // 依据运行模式刷新预期快捷方式目标与过时状态
    mockInstallStatus.expected_shortcut_target =
      mockInstallStatus.install_mode === "portable"
        ? mockInstallStatus.current_exe
        : mockInstallStatus.managed_path;
    if (req.update_shortcut) {
      mockInstallStatus.launcher_shortcut_exists = true;
      if (!mockInstallStatus.launcher_shortcut_path) {
        mockInstallStatus.launcher_shortcut_path = "C:\\Users\\Demo\\Desktop\\Sky Launcher.lnk";
      }
      mockInstallStatus.launcher_shortcut_target = mockInstallStatus.expected_shortcut_target;
      mockInstallStatus.launcher_shortcut_stale = false;
    } else {
      mockInstallStatus.launcher_shortcut_stale =
        mockInstallStatus.launcher_shortcut_exists &&
        mockInstallStatus.launcher_shortcut_target !== mockInstallStatus.expected_shortcut_target;
    }
    return { ...mockInstallStatus };
  }
  if (cleanPath === "/api/release/check" && method === "POST") {
    const res: ReleaseCheckResult = {
      has_update: false,
      latest: null,
      changelogs: [],
      build: mockConfig.app_build || 0,
      version: mockConfig.app_version || "0.1.0",
      is_dev_build: Boolean(mockConfig.is_dev_build)
    };
    return res;
  }
  if (cleanPath === "/api/release/announcements" && method === "GET") {
    const list: ReleaseAnnouncement[] = [];
    return list;
  }
  if (cleanPath === "/api/release/state" && method === "POST") {
    const patch = (body || {}) as {
      ann_seen?: number;
      dismissed_build?: number;
      pending_build?: number;
    };
    if (patch.ann_seen !== undefined) mockConfig.release_ann_seen = patch.ann_seen;
    if (patch.dismissed_build !== undefined) mockConfig.update_dismissed_build = patch.dismissed_build;
    if (patch.pending_build !== undefined) mockConfig.update_pending_build = patch.pending_build;
    return { ...mockConfig };
  }
  if (cleanPath === "/api/release/provenance" && method === "GET") {
    const view: ProvenanceView = {
      provenance: {
        status: "dev",
        summary: "Development build",
        detail: "Local development preview build",
        version: mockConfig.app_version || "0.1.0",
        build: mockConfig.app_build || 0
      },
      provenance_enabled: true,
      trusted_repo: mockConfig.trusted_repo || "mmlhl/sky-launcher",
      github_url: mockConfig.github_url || "https://github.com/mmlhl/sky-launcher/releases/latest",
      version: mockConfig.app_version || "0.1.0",
      build: mockConfig.app_build || 0,
      build_raw: mockConfig.app_build_raw || "dev",
      build_time: mockConfig.app_build_time,
      go_version: "go1.24",
      is_dev_build: Boolean(mockConfig.is_dev_build)
    };
    return view;
  }
  if (cleanPath === "/api/release/download" && method === "POST") {
    const latest = (body || {}) as ReleaseLatest;
    const total = latest.size && latest.size > 0 ? latest.size : 24 * 1024 * 1024;
    mockReleaseDownloadState = {
      status: "downloading",
      version: latest.version,
      build: latest.build,
      downloaded: Math.floor(total * 0.1),
      total,
      percent: 10,
      speed_bps: 4 * 1024 * 1024,
      sha256: latest.sha256
    };
    return { ...mockReleaseDownloadState };
  }
  if (cleanPath === "/api/release/download/status" && method === "GET") {
    if (mockReleaseDownloadState.status === "downloading") {
      const nextPercent = Math.min(100, mockReleaseDownloadState.percent + 30);
      const nextDownloaded = Math.floor((mockReleaseDownloadState.total * nextPercent) / 100);
      mockReleaseDownloadState = {
        ...mockReleaseDownloadState,
        downloaded: nextDownloaded,
        percent: nextPercent,
        status: nextPercent >= 100 ? "verifying" : "downloading"
      };
    } else if (mockReleaseDownloadState.status === "verifying") {
      mockReleaseDownloadState = {
        ...mockReleaseDownloadState,
        status: "ready",
        percent: 100,
        downloaded: mockReleaseDownloadState.total,
        speed_bps: 0,
        requires_confirm: false,
        provenance: {
          status: "verified",
          summary: "Provenance attestation verified",
          repo: mockConfig.trusted_repo
        }
      };
    }
    return { ...mockReleaseDownloadState };
  }
  if (cleanPath === "/api/release/download/cancel" && method === "POST") {
    mockReleaseDownloadState = {
      ...mockReleaseDownloadState,
      status: "cancelled",
      speed_bps: 0
    };
    return undefined;
  }
  if (cleanPath === "/api/release/apply" && method === "POST") {
    mockReleaseDownloadState = {
      ...mockReleaseDownloadState,
      status: "applying",
      speed_bps: 0
    };
    return undefined;
  }
  if (cleanPath === "/api/auth/capabilities" && method === "GET") {
    return { channels: mockAuthCapabilities };
  }
  if (cleanPath === "/api/auth/protocol/start" && method === "POST") {
    const req = (body || {}) as ProtocolAuthStartRequest;
    const mode = req.mode === "credentials" ? "credentials" : "qr";
    if (mode === "credentials") {
      if (!req.account_name?.trim() || !req.password) {
        throw new Error("请输入 Steam 账号名称和密码");
      }
      if (req.password === "bad") {
        throw new Error("账号或密码错误");
      }
      const sessionId = "cred-" + Math.random().toString(36).slice(2, 10);
      const state: ProtocolAuthState = {
        session_id: sessionId,
        channel: req.channel || "Steam",
        kind: "credentials",
        intent: req.intent || "add",
        account_id: req.account_id,
        status: "need_guard",
        step: 2,
        need_guard_code: true,
        guard_types: [3, 4],
        guard_hint: "",
        expires_at: Math.floor(Date.now() / 1000) + 180
      };
      mockProtocolSessions.set(sessionId, { state, polls: 0, mode });
      return { ...state };
    }
    const sessionId = "qr-" + Math.random().toString(36).slice(2, 10);
    const state: ProtocolAuthState = {
      session_id: sessionId,
      channel: req.channel || "Huawei",
      kind: "qr",
      intent: req.intent || "add",
      account_id: req.account_id,
      status: "waiting",
      step: 1,
      qr_data_url: buildMockQrDataUrl(req.channel || "Huawei"),
      qr_content: `https://mock.sky-launcher.local/qr/${sessionId}`,
      expires_at: Math.floor(Date.now() / 1000) + 180
    };
    mockProtocolSessions.set(sessionId, { state, polls: 0, mode });
    return { ...state };
  }
  if (cleanPath === "/api/auth/protocol/guard" && method === "POST") {
    const req = (body || {}) as ProtocolGuardCodeRequest;
    const entry = req.session_id ? mockProtocolSessions.get(req.session_id) : undefined;
    if (!entry) {
      throw new Error("Mock session not found or expired");
    }
    const code = (req.code || "").trim();
    if (code.length < 4 || code === "00000") {
      throw new Error("Steam 令牌验证码无效，请重新输入");
    }
    const res = finalizeMockProtocolAuth(entry.state);
    entry.state = {
      ...entry.state,
      status: "confirmed",
      step: 3,
      need_guard_code: false,
      account: res.account,
      duplicate_of: res.duplicate_of
    };
    return { ...entry.state };
  }
  if (cleanPath === "/api/auth/protocol/poll" && method === "GET") {
    const query = path.includes("?") ? path.slice(path.indexOf("?") + 1) : "";
    const sessionId = new URLSearchParams(query).get("session_id") || "";
    const entry = mockProtocolSessions.get(sessionId);
    if (!entry) {
      return {
        session_id: sessionId,
        channel: "Huawei",
        kind: "qr",
        intent: "add",
        status: "expired",
        step: 1,
        error_msg: "Mock session not found or expired"
      } as ProtocolAuthState;
    }
    if (entry.mode === "credentials") {
      if (entry.state.status === "need_guard" || entry.state.status === "exchanging") {
        entry.polls += 1;
        if (entry.polls >= 12) {
          const res = finalizeMockProtocolAuth(entry.state);
          entry.state = {
            ...entry.state,
            status: "confirmed",
            step: 3,
            need_guard_code: false,
            account: res.account,
            duplicate_of: res.duplicate_of
          };
        } else if (entry.polls >= 10) {
          entry.state = { ...entry.state, status: "exchanging", step: 2 };
        }
      }
      return { ...entry.state };
    }
    if (entry.state.status === "waiting" || entry.state.status === "scanned" || entry.state.status === "exchanging") {
      entry.polls += 1;
      if (entry.polls >= 6) {
        const res = finalizeMockProtocolAuth(entry.state);
        entry.state = {
          ...entry.state,
          status: "confirmed",
          step: 3,
          account: res.account,
          duplicate_of: res.duplicate_of
        };
      } else if (entry.polls >= 5) {
        entry.state = { ...entry.state, status: "exchanging", step: 2 };
      } else if (entry.polls >= 3) {
        entry.state = { ...entry.state, status: "scanned", step: 2 };
      }
    }
    return { ...entry.state };
  }
  if (cleanPath === "/api/auth/protocol/cancel" && method === "POST") {
    const { session_id } = (body || {}) as { session_id?: string };
    if (session_id) {
      const entry = mockProtocolSessions.get(session_id);
      if (entry && entry.state.status !== "confirmed") {
        entry.state = { ...entry.state, status: "canceled" };
      }
    }
    return undefined;
  }
  if (cleanPath === "/api/tools/open-url" && method === "POST") {
    return undefined;
  }
  if (cleanPath === "/api/window/drag" && method === "POST") {
    return undefined;
  }
  if (cleanPath === "/api/window/resize" && method === "POST") {
    return undefined;
  }
  if (cleanPath === "/api/window/control" && method === "POST") {
    const { action } = (body || {}) as { action?: "min" | "max" | "close" };
    if (action === "max") {
      mockWindowZoomed = !mockWindowZoomed;
    } else if (action === "min") {
      mockWindowZoomed = false;
    }
    return { zoomed: mockWindowZoomed };
  }
  if (cleanPath === "/api/window/state" && method === "GET") {
    return { zoomed: mockWindowZoomed };
  }
  return undefined;
}
