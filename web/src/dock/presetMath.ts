// @summary 容器预设布局纯数学求解引擎（1:1 移植后端 preset.go：grid/auto/top/right/dual）

export interface Chrome {
  bar: number;
  slotBX: number;
  slotBY: number;
  slotGap: number;
  stripPad: number;
  stripHead: number;
  split: number;
  centerPad: number;
}

export const DOCK_CHROME: Chrome = {
  bar: 24,
  slotBX: 2,
  slotBY: 2,
  slotGap: 5,
  stripPad: 4,
  stripHead: 26,
  split: 5,
  centerPad: 5
};

export const FREE_CHROME: Chrome = {
  bar: 34,
  slotBX: 12,
  slotBY: 6,
  slotGap: 6,
  stripPad: 0,
  stripHead: 0,
  split: 6,
  centerPad: 0
};

export const DEFAULT_TARGET = 16 / 9;
export const MAIN_KEEP = 0.58;

const PRESET_MIN_VIEW_W = 120;
const PRESET_MIN_VIEW_H = 68;
const PRESET_SCORE_TOLERANCE = 1e-9;

export type SolvedPresetId = "auto" | "top" | "right" | "dual" | "grid";
export type PresetZone = "center" | "top" | "right";

export interface LPlan {
  k: number;
  m: number;
  top: number;
  right: number;
}

export interface PresetItem {
  key: string;
  zone: PresetZone;
  x: number;
  y: number;
  w: number;
  h: number;
}

export interface PresetResult {
  preset: SolvedPresetId;
  items: PresetItem[];
  top: number;
  right: number;
  centerCols: number;
  centerKeys: string[];
  topKeys: string[];
  rightKeys: string[];
}

interface RectF {
  x: number;
  y: number;
  w: number;
  h: number;
}

export function isValidPresetId(preset: string): preset is SolvedPresetId {
  return (
    preset === "auto" ||
    preset === "top" ||
    preset === "right" ||
    preset === "dual" ||
    preset === "grid"
  );
}

function presetViewport(r: RectF, c: Chrome): [number, number] {
  return [r.w - c.slotBX, r.h - c.bar - c.slotBY];
}

function presetMidTopY(top: number, c: Chrome): number {
  return top > 0 ? top + c.split : 0;
}

function presetExactTop(k: number, w: number, c: Chrome, target: number): number {
  return (
    c.stripHead +
    2 * c.stripPad +
    c.bar +
    c.slotBY +
    ((w - 2 * c.stripPad - (k - 1) * c.slotGap) / k - c.slotBX) / target
  );
}

function presetExactRight(m: number, hmid: number, c: Chrome, target: number): number {
  return (
    2 * c.stripPad +
    c.slotBX +
    target * ((hmid - c.stripHead - 2 * c.stripPad - (m - 1) * c.slotGap) / m - c.bar - c.slotBY)
  );
}

function presetCenterRects(
  x0: number,
  y0: number,
  x1: number,
  y1: number,
  n: number,
  cols: number,
  c: Chrome
): RectF[] {
  const sx0 = x0 + c.centerPad;
  const sy0 = y0 + c.centerPad;
  const sx1 = x1 - c.centerPad;
  const sy1 = y1 - c.centerPad;
  const rows = Math.ceil(n / cols);
  const cw = (sx1 - sx0 - (cols - 1) * c.slotGap) / cols;
  const ch = (sy1 - sy0 - (rows - 1) * c.slotGap) / rows;
  const rects: RectF[] = [];
  for (let i = 0; i < n; i++) {
    rects.push({
      x: sx0 + (i % cols) * (cw + c.slotGap),
      y: sy0 + Math.floor(i / cols) * (ch + c.slotGap),
      w: cw,
      h: ch
    });
  }
  return rects;
}

function presetTopStripRects(w: number, k: number, top: number, c: Chrome): RectF[] {
  const tw = (w - 2 * c.stripPad - (k - 1) * c.slotGap) / k;
  const th = top - c.stripHead - 2 * c.stripPad;
  const y = c.stripHead + c.stripPad;
  const rects: RectF[] = [];
  for (let i = 0; i < k; i++) {
    rects.push({ x: c.stripPad + i * (tw + c.slotGap), y, w: tw, h: th });
  }
  return rects;
}

function presetRightStripRects(
  w: number,
  h: number,
  midY: number,
  m: number,
  right: number,
  c: Chrome
): RectF[] {
  const hmid = h - midY;
  const rw = right - 2 * c.stripPad;
  const rh = (hmid - c.stripHead - 2 * c.stripPad - (m - 1) * c.slotGap) / m;
  const x = w - right + c.stripPad;
  const y0 = midY + c.stripHead + c.stripPad;
  const rects: RectF[] = [];
  for (let j = 0; j < m; j++) {
    rects.push({ x, y: y0 + j * (rh + c.slotGap), w: rw, h: rh });
  }
  return rects;
}

function strictlyBetter(score: number, best: number): boolean {
  if (best === Number.NEGATIVE_INFINITY) {
    return score !== Number.NEGATIVE_INFINITY;
  }
  return score - best > PRESET_SCORE_TOLERANCE * Math.max(1, Math.abs(best));
}

function presetAutoSolve(
  n: number,
  k: number,
  m: number,
  w: number,
  h: number,
  c: Chrome,
  target: number,
  centerCols: number
): { plan: LPlan; feasible: boolean; score: number } {
  const top = k > 0 ? Math.min((1 - MAIN_KEEP) * h, presetExactTop(k, w, c, target)) : 0;
  let hmid = h - top;
  if (k > 0) hmid -= c.split;
  const right =
    m > 0 ? Math.max(0, Math.min((1 - MAIN_KEEP) * w, presetExactRight(m, hmid, c, target))) : 0;

  const plan: LPlan = { k, m, top, right };
  const midY = presetMidTopY(top, c);
  let x1 = w - right;
  if (m > 0) x1 -= c.split;

  const centerRs = presetCenterRects(0, midY, x1, h, centerCols, centerCols, c);
  const topRs = k > 0 ? presetTopStripRects(w, k, top, c) : [];
  const rightRs = m > 0 ? presetRightStripRects(w, h, midY, m, right, c) : [];

  let minSmallArea = Number.POSITIVE_INFINITY;
  let maxSmallArea = 0;
  let allBig = true;
  let cost = 0;

  for (const r of [...topRs, ...rightRs]) {
    const [vw, vh] = presetViewport(r, c);
    const area = vw * vh;
    if (area < minSmallArea) minSmallArea = area;
    if (area > maxSmallArea) maxSmallArea = area;
    if (vw < PRESET_MIN_VIEW_W || vh < PRESET_MIN_VIEW_H) allBig = false;
    const aspect = vw / vh;
    const d = Math.log(aspect / target);
    const penalty = aspect < 1 ? 4 : 1;
    cost += d * d * penalty;
  }

  const [mainVW, mainVH] = presetViewport(centerRs[0], c);
  for (const r of centerRs) {
    const [vw, vh] = presetViewport(r, c);
    if (vw < PRESET_MIN_VIEW_W || vh < PRESET_MIN_VIEW_H) allBig = false;
  }

  const mainArea = mainVW * mainVH;
  const mainAspect = mainVW / mainVH;
  const dm = Math.log(mainAspect / target);
  const mainPenalty = mainAspect < target ? 3 : 1;
  cost += dm * dm * mainPenalty;

  const feasible = mainArea > 0 && mainArea >= 2 * maxSmallArea && allBig;
  const rawScore = Math.sqrt(minSmallArea * mainArea) * Math.exp(-cost);
  const score = Number.isFinite(rawScore) ? rawScore : Number.NEGATIVE_INFINITY;
  return { plan, feasible, score };
}

export function planAuto(
  n: number,
  w: number,
  h: number,
  c: Chrome = DOCK_CHROME,
  target = DEFAULT_TARGET,
  centerCols = 1
): LPlan {
  if (n <= 1) return { k: 0, m: 0, top: 0, right: 0 };
  const a = n - 1;
  let bestFeasible: LPlan | null = null;
  let bestAny: LPlan | null = null;
  let bestFeasibleScore = Number.NEGATIVE_INFINITY;
  let bestAnyScore = Number.NEGATIVE_INFINITY;

  for (let k = 0; k <= a; k++) {
    const m = a - k;
    const cand = presetAutoSolve(n, k, m, w, h, c, target, centerCols);
    if (strictlyBetter(cand.score, bestAnyScore)) {
      bestAny = cand.plan;
      bestAnyScore = cand.score;
    }
    if (cand.feasible && strictlyBetter(cand.score, bestFeasibleScore)) {
      bestFeasible = cand.plan;
      bestFeasibleScore = cand.score;
    }
  }
  return bestFeasible ?? bestAny ?? { k: 0, m: 0, top: 0, right: 0 };
}

export function pickGridCols(
  n: number,
  w: number,
  h: number,
  c: Chrome = DOCK_CHROME,
  target = DEFAULT_TARGET
): number {
  let bestCols = 1;
  let bestDev = Number.POSITIVE_INFINITY;
  let bestDiv = false;
  for (let cols = 1; cols <= n; cols++) {
    const rows = Math.ceil(n / cols);
    const cw = (w - 2 * c.centerPad - (cols - 1) * c.slotGap) / cols - c.slotBX;
    const ch = (h - 2 * c.centerPad - (rows - 1) * c.slotGap) / rows - c.bar - c.slotBY;
    if (cw <= 0 || ch <= 0) continue;
    const dev = Math.abs(Math.log(cw / ch / target));
    const div = n % cols === 0;
    const strictlyCloser =
      bestDev === Number.POSITIVE_INFINITY ||
      bestDev - dev > PRESET_SCORE_TOLERANCE * Math.max(1, bestDev);
    const tied =
      !strictlyCloser && !(dev - bestDev > PRESET_SCORE_TOLERANCE * Math.max(1, dev));
    if (strictlyCloser || (tied && div && !bestDiv)) {
      bestCols = cols;
      bestDev = dev;
      bestDiv = div;
    }
  }
  return bestCols;
}

export function solvePreset(
  presetInput: string,
  keys: string[],
  w: number,
  h: number,
  c: Chrome = DOCK_CHROME,
  primaryKeys: string[] = [],
  target = DEFAULT_TARGET
): PresetResult {
  const preset: SolvedPresetId = isValidPresetId(presetInput) ? presetInput : "grid";
  const n = keys.length;
  if (n === 0) {
    return {
      preset,
      items: [],
      top: 0,
      right: 0,
      centerCols: 1,
      centerKeys: [],
      topKeys: [],
      rightKeys: []
    };
  }

  const keySet = new Set(keys);
  const main = primaryKeys.find((k) => keySet.has(k)) ?? keys[0];

  let centerList: string[] = [];
  let topList: string[] = [];
  let rightList: string[] = [];
  let cols = 1;
  let topT = 0;
  let rightT = 0;

  if (preset === "grid") {
    centerList = [...keys];
    cols = pickGridCols(n, w, h, c, target);
  } else if (preset === "dual") {
    const second =
      primaryKeys.find((k) => k !== main && keySet.has(k)) ??
      keys.find((k) => k !== main);
    centerList = second !== undefined ? [main, second] : [main];
    const aux = keys.filter((k) => k !== main && k !== second);
    const dualN = Math.max(1, n - 1);
    const plan = planAuto(dualN, w, h, c, target, 2);
    topList = aux.slice(0, plan.k);
    rightList = aux.slice(plan.k);
    cols = centerList.length >= 2 ? 2 : 1;
    topT = topList.length > 0 ? plan.top : 0;
    rightT = rightList.length > 0 ? plan.right : 0;
  } else if (preset === "top") {
    const k = n - 1;
    centerList = [main];
    topList = keys.filter((k2) => k2 !== main);
    if (k > 0) {
      topT = Math.min((1 - MAIN_KEEP) * h, presetExactTop(k, w, c, target));
    }
  } else if (preset === "right") {
    const m = n - 1;
    centerList = [main];
    rightList = keys.filter((k2) => k2 !== main);
    if (m > 0) {
      rightT = Math.max(0, Math.min((1 - MAIN_KEEP) * w, presetExactRight(m, h, c, target)));
    }
  } else {
    const plan = planAuto(n, w, h, c, target, 1);
    centerList = [main];
    const others = keys.filter((k2) => k2 !== main);
    topList = others.slice(0, plan.k);
    rightList = others.slice(plan.k);
    topT = plan.top;
    rightT = plan.right;
  }

  const k = topList.length;
  const m = rightList.length;
  const midY = presetMidTopY(topT, c);
  let x1 = w - rightT;
  if (m > 0) x1 -= c.split;

  const centerRs = presetCenterRects(0, midY, x1, h, centerList.length, cols, c);
  const topRs = k > 0 ? presetTopStripRects(w, k, topT, c) : [];
  const rightRs = m > 0 ? presetRightStripRects(w, h, midY, m, rightT, c) : [];

  const place = new Map<string, { zone: PresetZone; rect: RectF }>();
  centerList.forEach((key, i) => place.set(key, { zone: "center", rect: centerRs[i] }));
  topList.forEach((key, i) => place.set(key, { zone: "top", rect: topRs[i] }));
  rightList.forEach((key, i) => place.set(key, { zone: "right", rect: rightRs[i] }));

  const items: PresetItem[] = keys.map((key) => {
    const p = place.get(key)!;
    return {
      key,
      zone: p.zone,
      x: p.rect.x,
      y: p.rect.y,
      w: p.rect.w,
      h: p.rect.h
    };
  });

  return {
    preset,
    items,
    top: topT,
    right: rightT,
    centerCols: cols,
    centerKeys: centerList,
    topKeys: topList,
    rightKeys: rightList
  };
}

export function solvePresetRects(
  preset: string,
  keys: string[],
  wa: { x: number; y: number; w: number; h: number },
  primaryKeys: string[] = [],
  chrome: Chrome = DOCK_CHROME
): PresetResult {
  const res = solvePreset(preset, keys, wa.w, wa.h, chrome, primaryKeys, DEFAULT_TARGET);
  return {
    ...res,
    items: res.items.map((item) => ({
      ...item,
      x: item.x + wa.x,
      y: item.y + wa.y
    }))
  };
}
