// @summary 后端 HTTP API 类型安全请求封装（支持 ?mock=1 离线预览与结构化错误码翻译）
import { handleMockRequest, isMockMode } from "./mock";
import { t } from "../i18n";

export interface ApiResponse<T> {
  ok: boolean;
  code?: string;
  data?: T;
  error?: string;
}

export interface WindowState {
  zoomed: boolean;
}

export interface TunnelStatus {
  provider: string;
  ready: boolean;
  detail?: string;
}

export interface AppConfig {
  game_dir: string;
  mirror_root: string;
  steam_mode: "auto" | "native" | "stub";
  steam_game_lang?: string;
  launch_stagger_ms?: number;
  max_launch_failures?: number;
  auto_enter: boolean;
  default_quality_mode: string;
  default_quality_fps: number;
  default_display_mode: string;
  mask_titles: boolean;
  rail_width: number;
  locale: string;
  oauth_proxy: string;
  auto_failover: boolean;
  small_window: boolean;
  small_window_min_w: number;
  small_window_min_h: number;
  default_layout_mode: string;
  mouse_arbiter: boolean;
  mouse_arbiter_min: number;
  idle_power_save: boolean;
  idle_cpu_cap: number;
  idle_trim_sec: number;
  game_valid: boolean;
  steam_running: boolean;
  steam_logged_in: boolean;
  steam_active_id?: string;
  data_dir: string;
  same_drive_ok: boolean;
  agreement_accepted?: boolean;
  agreement_version?: number;
  release_ann_seen?: number;
  update_dismissed_build?: number;
  update_pending_build?: number;
  app_version?: string;
  app_build?: number;
  app_build_raw?: string;
  app_build_time?: string;
  is_dev_build?: boolean;
  github_url?: string;
  trusted_repo?: string;
}

export interface ReleaseLatest {
  version: string;
  build: number;
  download_url: string;
  direct_url?: string;
  sha256?: string;
  size?: number;
  attestation_url?: string;
  commit_sha?: string;
  run_url?: string;
  changelog?: string;
  force?: boolean;
  published_at?: string;
}

export interface VersionChangelog {
  version: string;
  build: number;
  changelog: string;
  published_at?: string;
}

export interface ReleaseCheckResult {
  has_update: boolean;
  latest: ReleaseLatest | null;
  changelogs: VersionChangelog[];
  build: number;
  version: string;
  is_dev_build: boolean;
}

export interface ReleaseAnnouncementContent {
  author_words?: string;
  fixes?: string[];
  updates?: string[];
}

export interface ReleaseAnnouncement {
  id: number;
  type: "update" | "notification";
  title: string;
  content: ReleaseAnnouncementContent;
  version: number;
  build_code?: number | null;
  created_at?: string;
}

export interface ProvenanceResult {
  status: "verified" | "disabled" | "dev" | "unverified" | "mismatch";
  summary: string;
  detail?: string;
  sha256?: string;
  repo?: string;
  workflow?: string;
  commit_sha?: string;
  run_url?: string;
  version?: string;
  build?: number;
  verified_at?: string;
  from_cache?: boolean;
}

export interface ProvenanceView {
  provenance: ProvenanceResult;
  provenance_enabled: boolean;
  trusted_repo: string;
  github_url: string;
  current_exe?: string;
  version: string;
  build: number;
  build_raw: string;
  build_time?: string;
  go_version?: string;
  is_dev_build: boolean;
}

export interface ReleaseDownloadState {
  status: "idle" | "downloading" | "verifying" | "ready" | "applying" | "error" | "cancelled";
  version?: string;
  build?: number;
  downloaded: number;
  total: number;
  percent: number;
  speed_bps: number;
  sha256?: string;
  provenance?: ProvenanceResult | null;
  requires_confirm?: boolean;
  warning?: string;
  error?: string;
}

export type AuthRouteKind = "protocol" | "web";

export interface AuthRouteDescriptor {
  route: AuthRouteKind;
  protocol_kind?: string;
  supports_credentials?: boolean;
  recommended?: boolean;
  available: boolean;
}

export interface AuthChannelCapability {
  channel: string;
  default_route: AuthRouteKind;
  routes: AuthRouteDescriptor[];
}

export interface ProtocolAuthStartRequest {
  channel: string;
  intent: "add" | "bind" | "login";
  account_id?: string;
  mode?: "qr" | "credentials";
  account_name?: string;
  password?: string;
}

export interface ProtocolGuardCodeRequest {
  session_id: string;
  code: string;
  code_type?: number;
}

export interface ProtocolAuthState {
  session_id: string;
  channel: string;
  kind: string;
  intent: "add" | "bind" | "login";
  account_id?: string;
  status: "waiting" | "scanned" | "need_guard" | "exchanging" | "confirmed" | "expired" | "failed" | "canceled";
  step: number;
  qr_data_url?: string;
  qr_content?: string;
  expires_at?: number;
  need_guard_code?: boolean;
  guard_types?: number[];
  guard_hint?: string;
  error_code?: string;
  error_msg?: string;
  account?: Account;
  duplicate_of?: { id: string; label: string };
}

export interface ChannelBinding {
  channel: string;
  player_id: string;
  alias?: string;
  last_login_at?: string;
  last_error?: string;
  authorized: boolean;
  session_saved: boolean;
  token_valid: boolean;
  token_valid_until?: string;
  auth_route?: AuthRouteKind;
}

export interface DuplicateRef {
  id: string;
  label: string;
}

export interface Account {
  id: string;
  label: string;
  channel: string;
  tgc_uuid?: string;
  created_at?: string;
  last_login_at?: string;
  tags?: string[];
  quality_mode?: string;
  quality_fps?: number;
  display_mode?: string;
  auto_enter_mode?: "" | "on" | "off";
  last_error?: string;
  session_saved: boolean;
  token_valid: boolean;
  token_valid_until?: string;
  matches_current_steam?: boolean;
  bindings: ChannelBinding[];
  duplicates?: DuplicateRef[];
}

export interface AddAccountResult {
  account: Account;
  duplicate_of?: DuplicateRef;
}

export interface AccountPatch {
  label?: string;
  tags?: string[];
  quality_mode?: string;
  quality_fps?: number;
  display_mode?: string;
  auto_enter_mode?: "" | "on" | "off";
}

export interface RunningInstance {
  instance_id: string;
  label?: string;
  channel: string;
  pid: number;
  status: string;
  steamclient_loaded: boolean;
  hook_count: number;
  hook_cleaned: boolean;
  used_stub: boolean;
  recovered?: boolean;
  started_at: string;
}

export interface LaunchFailure {
  id: string;
  label: string;
  channel: string;
  error: string;
}

export interface LaunchSkipped {
  id: string;
  label: string;
  reason: string;
  kept_id?: string;
  kept_label?: string;
}

export interface LaunchResult {
  instances?: RunningInstance[];
  failed?: LaunchFailure[];
  skipped?: LaunchSkipped[];
  need_confirm?: boolean;
  ready_ids?: string[];
}

export interface WorkArea {
  x: number;
  y: number;
  w: number;
  h: number;
}

export interface WindowRect {
  x: number;
  y: number;
  w: number;
  h: number;
}

export interface LayoutPlanResult {
  work_area: WorkArea;
  mode: string;
  requested_mode: string;
  feasible: boolean;
  reason?: string;
  cols?: number;
  rows?: number;
  window_w?: number;
  window_h?: number;
  small_window: boolean;
  rects: WindowRect[];
}

export interface ArrangeResult {
  arranged: number;
  mode: string;
  feasible: boolean;
  reason?: string;
}

export interface LaunchOptions {
  ids: string[];
  skip_failed?: boolean;
  layout_mode?: string;
  cols?: number;
  rows?: number;
  small_window?: boolean;
  display_mode?: string;
  quality_mode?: string;
  quality_fps?: number;
  auto_enter?: boolean;
}

export interface MonitorInfo {
  index: number;
  primary: boolean;
  work_area: WorkArea;
  bounds: WorkArea;
}

export interface CapturedRect {
  account_id: string;
  label?: string;
  hwnd?: number;
  x: number;
  y: number;
  w: number;
  h: number;
  z_order: number;
}

export interface CapturedRectsResult {
  screen_w: number;
  screen_h: number;
  rects: CapturedRect[];
}

export type DockMonitorTarget = "primary" | "secondary" | "custom";
export type DockPresetId = "grid" | "auto" | "top" | "right" | "dual" | "custom";

export interface DockContainer {
  id: string;
  name: string;
  monitor: DockMonitorTarget | string;
  x?: number;
  y?: number;
  w?: number;
  h?: number;
  preset: DockPresetId | string;
  auto_swap_focus: boolean;
  primary_keys?: string[];
  account_ids: string[];
  layout_json?: string;
}

export interface GroupSlot {
  account_id: string;
  enabled: boolean;
  display_mode?: string;
  quality_mode?: string;
  quality_fps?: number;
  auto_enter?: boolean;
  has_rect?: boolean;
  x?: number;
  y?: number;
  w?: number;
  h?: number;
  z_order?: number;
}

export type LaunchGroupMode = "dock" | "free" | "fullscreen";

export interface LaunchGroup {
  id: string;
  name: string;
  mode: LaunchGroupMode | string;
  layout_mode: string;
  small_window: boolean;
  stop_first: boolean;
  auto_wall: boolean;
  display_mode?: string;
  quality_mode?: string;
  quality_fps?: number;
  auto_enter: boolean;
  screen_w?: number;
  screen_h?: number;
  slots: GroupSlot[];
  docks?: DockContainer[];
  created_at: string;
  updated_at: string;
}

export interface WallStatus {
  open: boolean;
  count?: number;
}

export interface DockSlotInfo {
  key?: string;
  account_id: string;
  label: string;
  channel?: string;
  pid?: number;
  hwnd?: number;
  status?: string;
  zone?: string;
  rect?: WindowRect;
  primary?: boolean;
}

export interface DockSavedLayout {
  version?: number;
  preset?: string;
  base_preset?: string;
  top?: number;
  right?: number;
  top_collapsed?: boolean;
  right_collapsed?: boolean;
  center_cols?: number;
  order?: string[];
  primary_keys?: string[];
  zones?: {
    center: string[];
    top: string[];
    right: string[];
  };
}

export interface DockPeerSummary {
  dock_id: string;
  name: string;
  count: number;
}

export interface DockState {
  group_id: string;
  group_name?: string;
  dock_id: string;
  name: string;
  preset: DockPresetId | string;
  auto_swap_focus: boolean;
  primary_keys: string[];
  layout_json?: string;
  is_origin?: boolean;
  origin_name?: string;
  merge_hint?: string;
  group_dirty?: boolean;
  other_docks?: DockPeerSummary[];
  slots: DockSlotInfo[];
}

export interface DockSavePayload {
  group_id?: string;
  dock_id: string;
  preset: string;
  auto_swap_focus: boolean;
  primary_keys: string[];
  layout_json: string;
  persist?: boolean;
}

export interface BackupSummary {
  cancelled: boolean;
  path?: string;
  accounts: number;
  groups: number;
  tokens: number;
  profiles: number;
}

export interface ShortcutResult {
  path: string;
  name: string;
}

export type InstallMode = "" | "managed" | "portable";
export type InstallOlderAction = "" | "launch_managed";
export type InstallNewerAction = "" | "auto_replace";

export interface InstallStatusView {
  install_mode: InstallMode | string;
  older_action: InstallOlderAction | string;
  newer_action: InstallNewerAction | string;
  current_exe: string;
  managed_path: string;
  is_managed: boolean;
  managed_exists: boolean;
  managed_version?: string;
  managed_build?: number;
  is_dev_build: boolean;
  in_volatile_dir: boolean;
  launcher_shortcut_exists: boolean;
  launcher_shortcut_path?: string;
  launcher_shortcut_target?: string;
  launcher_shortcut_stale: boolean;
  expected_shortcut_target: string;
}

export interface InstallModeUpdateRequest {
  mode?: InstallMode;
  older_action?: InstallOlderAction;
  newer_action?: InstallNewerAction;
  reset_remembered?: boolean;
  migrate_now?: boolean;
  launch_migrated?: boolean;
  update_shortcut?: boolean;
  clean_managed?: boolean;
}

export interface StorageStats {
  mirror_bytes: number;
  mirror_count: number;
  cache_bytes: number;
  profiles_bytes: number;
  total_bytes: number;
  mirror_root: string;
  data_dir: string;
}

export interface FactoryResetResult {
  done: string[];
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  if (isMockMode()) {
    return handleMockRequest(method, path, body) as Promise<T>;
  }
  const resp = await fetch(path, {
    method,
    headers: body !== undefined ? { "Content-Type": "application/json" } : undefined,
    body: body !== undefined ? JSON.stringify(body) : undefined
  });
  const parsed = (await resp.json()) as ApiResponse<T>;
  if (!resp.ok || !parsed.ok) {
    const codeKey = parsed.code ? `errors.${parsed.code}` : "";
    const translated = codeKey ? t(codeKey) : "";
    const msg =
      parsed.error ||
      (translated && translated !== codeKey ? translated : "") ||
      parsed.code ||
      `HTTP ${resp.status}`;
    throw new Error(msg);
  }
  return parsed.data as T;
}

export function apiGet<T>(path: string): Promise<T> {
  return request<T>("GET", path);
}

export function apiPost<T>(path: string, body?: unknown): Promise<T> {
  return request<T>("POST", path, body);
}

export function apiPut<T>(path: string, body?: unknown): Promise<T> {
  return request<T>("PUT", path, body);
}

export function apiPatch<T>(path: string, body?: unknown): Promise<T> {
  return request<T>("PATCH", path, body);
}

export function apiDelete<T>(path: string): Promise<T> {
  return request<T>("DELETE", path);
}

export function exportBackup(): Promise<BackupSummary> {
  return apiPost<BackupSummary>("/api/data/export", {});
}

export function importBackup(): Promise<BackupSummary> {
  return apiPost<BackupSummary>("/api/data/import", {});
}

export function getStorageStats(): Promise<StorageStats> {
  return apiGet<StorageStats>("/api/tools/storage");
}

export function factoryReset(): Promise<FactoryResetResult> {
  return apiPost<FactoryResetResult>("/api/tools/factory-reset", {});
}

export function createAccountShortcut(accountId: string): Promise<ShortcutResult> {
  return apiPost<ShortcutResult>("/api/shortcuts/account", { account_id: accountId });
}

export function createGroupShortcut(groupId: string): Promise<ShortcutResult> {
  return apiPost<ShortcutResult>("/api/shortcuts/group", { group_id: groupId });
}

export function createLauncherShortcut(): Promise<ShortcutResult> {
  return apiPost<ShortcutResult>("/api/shortcuts/launcher", {});
}

export function getInstallStatus(): Promise<InstallStatusView> {
  return apiGet<InstallStatusView>("/api/install/status");
}

export function updateInstallMode(req: InstallModeUpdateRequest): Promise<InstallStatusView> {
  return apiPost<InstallStatusView>("/api/install/mode", req);
}

export function acceptAgreement(): Promise<AppConfig> {
  return apiPost<AppConfig>("/api/agreement/accept", {});
}

export function quitApp(): Promise<void> {
  return apiPost<void>("/api/app/quit", {});
}

export function releaseCheck(sinceBuild = 0): Promise<ReleaseCheckResult> {
  return apiPost<ReleaseCheckResult>("/api/release/check", { since_build: sinceBuild });
}

export function releaseAnnouncements(since = 0): Promise<ReleaseAnnouncement[]> {
  return apiGet<ReleaseAnnouncement[]>(`/api/release/announcements?since=${since}`);
}

export function updateReleaseState(patch: {
  ann_seen?: number;
  dismissed_build?: number;
  pending_build?: number;
}): Promise<AppConfig> {
  return apiPost<AppConfig>("/api/release/state", patch);
}

export function getProvenance(refresh = false): Promise<ProvenanceView> {
  return apiGet<ProvenanceView>(`/api/release/provenance?refresh=${refresh ? "1" : "0"}`);
}

export function startReleaseDownload(latest: ReleaseLatest): Promise<ReleaseDownloadState> {
  return apiPost<ReleaseDownloadState>("/api/release/download", latest);
}

export function getReleaseDownloadStatus(): Promise<ReleaseDownloadState> {
  return apiGet<ReleaseDownloadState>("/api/release/download/status");
}

export function cancelReleaseDownload(): Promise<void> {
  return apiPost<void>("/api/release/download/cancel", {});
}

export function applyReleaseUpdate(forceUnverified = false): Promise<void> {
  return apiPost<void>("/api/release/apply", { force_unverified: forceUnverified });
}

export function openExternalUrl(url: string): Promise<void> {
  return apiPost<void>("/api/tools/open-url", { url });
}

export function getAuthCapabilities(): Promise<{ channels: AuthChannelCapability[] }> {
  return apiGet<{ channels: AuthChannelCapability[] }>("/api/auth/capabilities");
}

export function startProtocolAuth(req: ProtocolAuthStartRequest): Promise<ProtocolAuthState> {
  return apiPost<ProtocolAuthState>("/api/auth/protocol/start", req);
}

export function submitProtocolGuardCode(req: ProtocolGuardCodeRequest): Promise<ProtocolAuthState> {
  return apiPost<ProtocolAuthState>("/api/auth/protocol/guard", req);
}

export function pollProtocolAuth(sessionId: string): Promise<ProtocolAuthState> {
  return apiGet<ProtocolAuthState>(`/api/auth/protocol/poll?session_id=${encodeURIComponent(sessionId)}`);
}

export function cancelProtocolAuth(sessionId: string): Promise<void> {
  return apiPost<void>("/api/auth/protocol/cancel", { session_id: sessionId });
}

export function windowDrag(): Promise<void> {
  return apiPost<void>("/api/window/drag", {});
}

export function windowResize(edge: string): Promise<void> {
  return apiPost<void>("/api/window/resize", { edge });
}

export function windowControl(action: "min" | "max" | "close"): Promise<WindowState> {
  return apiPost<WindowState>("/api/window/control", { action });
}

export function windowState(): Promise<WindowState> {
  return apiGet<WindowState>("/api/window/state");
}
