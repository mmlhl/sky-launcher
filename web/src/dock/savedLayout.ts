// @summary 容器自定义布局纯逻辑：保存校验、区域恢复、主位原位互换、槽位对账与缩略图预览计算
import type { DockSavedLayout } from "../api/client";
import { DOCK_CHROME, type Chrome } from "./presetMath";

export interface DockZones {
  center: string[];
  top: string[];
  right: string[];
}

export interface SavedLayoutPreviewItem {
  key: string;
  zone: "center" | "top" | "right";
  x: number;
  y: number;
  w: number;
  h: number;
}

export function cloneDockZones(zones: DockZones): DockZones {
  return {
    center: [...zones.center],
    top: [...zones.top],
    right: [...zones.right]
  };
}

export function parseSavedLayout(raw?: string): DockSavedLayout | null {
  if (!raw || !raw.trim()) return null;
  try {
    const parsed = JSON.parse(raw) as unknown;
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return null;
    return parsed as DockSavedLayout;
  } catch {
    return null;
  }
}

function isStringArray(v: unknown): v is string[] {
  return Array.isArray(v) && v.every((x) => typeof x === "string" && x.length > 0);
}

/**
 * 借鉴国服 shouldRestoreLayout 的简洁判定：
 * 仅当容器 preset 为 custom、layoutJson 含合法 zones、且 zones 中的账号集合与当前账号集合完全一致时，
 * 直接按保存的自定义布局恢复；账号集合变化时平滑回退到预设引擎，避免残缺或错位。
 */
export function shouldRestoreSavedLayout(
  preset: string | undefined,
  layoutJson: string | undefined,
  accountIds: string[]
): DockSavedLayout | null {
  if (preset !== "custom" || accountIds.length === 0) return null;
  const parsed = parseSavedLayout(layoutJson);
  if (!parsed || !parsed.zones) return null;
  const { center, top, right } = parsed.zones;
  if (!isStringArray(center) || !isStringArray(top) || !isStringArray(right)) return null;

  const savedKeys = [...center, ...top, ...right];
  const savedSet = new Set(savedKeys);
  const remoteSet = new Set(accountIds);
  if (savedKeys.length !== savedSet.size || savedSet.size !== remoteSet.size) return null;
  for (const id of savedSet) {
    if (!remoteSet.has(id)) return null;
  }
  return parsed;
}

/** 在自定义区域内把目标账号与主位 center[0] 原位互换，其余槽位所在区域与顺序完全不变。 */
export function swapPrimaryInZones(zones: DockZones, targetKey: string, dual = false): DockZones {
  const next = cloneDockZones(zones);
  if (!targetKey || next.center.length === 0) return next;
  if (next.center[0] === targetKey) return next;

  const centerIdx = next.center.indexOf(targetKey);
  if (centerIdx > 0) {
    if (dual) {
      [next.center[0], next.center[centerIdx]] = [next.center[centerIdx], next.center[0]];
    } else {
      [next.center[0], next.center[centerIdx]] = [next.center[centerIdx], next.center[0]];
    }
    return next;
  }

  const topIdx = next.top.indexOf(targetKey);
  if (topIdx >= 0) {
    const oldMain = next.center[0];
    next.center[0] = targetKey;
    next.top[topIdx] = oldMain;
    return next;
  }

  const rightIdx = next.right.indexOf(targetKey);
  if (rightIdx >= 0) {
    const oldMain = next.center[0];
    next.center[0] = targetKey;
    next.right[rightIdx] = oldMain;
    return next;
  }

  return next;
}

/** 槽位增减（拆出/关闭/合并）时原地维护自定义区域归属，避免整个布局跳回预设。 */
export function reconcileZones(
  zones: DockZones,
  accountIds: string[],
  mergeHint?: string
): DockZones {
  const valid = new Set(accountIds);
  const next: DockZones = {
    center: zones.center.filter((id) => valid.has(id)),
    top: zones.top.filter((id) => valid.has(id)),
    right: zones.right.filter((id) => valid.has(id))
  };
  const present = new Set([...next.center, ...next.top, ...next.right]);
  const added = accountIds.filter((id) => !present.has(id));

  for (const id of added) {
    if (mergeHint === "top") {
      next.top.push(id);
    } else if (mergeHint === "right") {
      next.right.push(id);
    } else if (mergeHint === "center") {
      next.center.unshift(id);
    } else {
      next.center.push(id);
    }
  }

  // 主区被清空时自动从副区提拔第一个槽位补主，避免中央黑洞。
  if (next.center.length === 0) {
    if (next.top.length > 0) {
      next.center.push(next.top.shift()!);
    } else if (next.right.length > 0) {
      next.center.push(next.right.shift()!);
    }
  }
  return next;
}

/** 按保存的自定义布局计算多屏画布上的槽位预览矩形（与容器内部排版保持一致）。 */
export function computeSavedLayoutPreviewRects(
  saved: DockSavedLayout,
  rectW: number,
  rectH: number,
  chrome: Chrome = DOCK_CHROME
): SavedLayoutPreviewItem[] {
  const zones = saved.zones;
  if (!zones || rectW <= 0 || rectH <= 0) return [];

  const items: SavedLayoutPreviewItem[] = [];
  const hasTop = zones.top.length > 0 && !saved.top_collapsed;
  const hasRight = zones.right.length > 0 && !saved.right_collapsed;

  const topH = hasTop
    ? Math.max(80, Math.min(rectH * 0.48, saved.top && saved.top > 0 ? saved.top : rectH * 0.25))
    : 0;
  const rightW = hasRight
    ? Math.max(120, Math.min(rectW * 0.48, saved.right && saved.right > 0 ? saved.right : rectW * 0.25))
    : 0;

  if (hasTop) {
    const gap = chrome.slotGap;
    const pad = chrome.stripPad;
    const availW = Math.max(20, rectW - pad * 2 - gap * Math.max(0, zones.top.length - 1));
    const itemW = availW / zones.top.length;
    const itemH = Math.max(16, topH - pad * 2);
    zones.top.forEach((key, idx) => {
      items.push({
        key,
        zone: "top",
        x: pad + idx * (itemW + gap),
        y: pad,
        w: itemW,
        h: itemH
      });
    });
  }

  const midY = hasTop ? topH + chrome.split : 0;
  const midH = Math.max(20, rectH - midY);
  const centerW = Math.max(20, rectW - (hasRight ? rightW + chrome.split : 0));

  if (zones.center.length > 0) {
    const cols = Math.max(1, Math.min(zones.center.length, saved.center_cols || (zones.center.length >= 2 ? 2 : 1)));
    const rows = Math.ceil(zones.center.length / cols);
    const pad = chrome.centerPad;
    const gap = chrome.slotGap;
    const cellW = Math.max(16, (centerW - pad * 2 - gap * Math.max(0, cols - 1)) / cols);
    const cellH = Math.max(16, (midH - pad * 2 - gap * Math.max(0, rows - 1)) / rows);
    zones.center.forEach((key, idx) => {
      const col = idx % cols;
      const row = Math.floor(idx / cols);
      items.push({
        key,
        zone: "center",
        x: pad + col * (cellW + gap),
        y: midY + pad + row * (cellH + gap),
        w: cellW,
        h: cellH
      });
    });
  }

  if (hasRight) {
    const pad = chrome.stripPad;
    const gap = chrome.slotGap;
    const x = centerW + chrome.split + pad;
    const itemW = Math.max(16, rightW - pad * 2);
    const itemH = Math.max(16, (midH - pad * 2 - gap * Math.max(0, zones.right.length - 1)) / zones.right.length);
    zones.right.forEach((key, idx) => {
      items.push({
        key,
        zone: "right",
        x,
        y: midY + pad + idx * (itemH + gap),
        w: itemW,
        h: itemH
      });
    });
  }

  return items;
}
