// @summary 账号列表四视图分组（平铺/标签/渠道/时间）、搜索与排序逻辑
import { computed, ref, type Ref } from "vue";
import type { Account, RunningInstance } from "../api/client";

export type GroupMode = "flat" | "tag" | "channel" | "time";
export type SortMode = "custom" | "name" | "recent" | "running";

export interface AccountSection {
  key: string;
  label: string;
  tag?: string;
  untagged?: boolean;
  rows: Account[];
  draggable: boolean;
}

export function useAccountList(
  accounts: Ref<Account[]>,
  instanceMap: Ref<Map<string, RunningInstance>>,
  labels: Ref<{ untagged: string; recent7d: string; d8to30: string; over30d: string }>
) {
  const query = ref("");
  const groupMode = ref<GroupMode>("flat");
  const sortMode = ref<SortMode>("custom");

  const filtered = computed(() => {
    const q = query.value.trim().toLowerCase();
    return accounts.value.filter((a) => {
      if (!q) return true;
      if (a.label.toLowerCase().includes(q)) return true;
      if (a.channel.toLowerCase().includes(q)) return true;
      if ((a.bindings || []).some((b) => b.channel.toLowerCase().includes(q) || (b.alias || "").toLowerCase().includes(q))) {
        return true;
      }
      return (a.tags || []).some((t) => t.toLowerCase().includes(q));
    });
  });

  const sections = computed<AccountSection[]>(() => {
    const accs = filtered.value;
    if (groupMode.value === "flat") {
      const rows = sortList(accs, sortMode.value, instanceMap.value);
      return [{ key: "flat", label: "", rows, draggable: sortMode.value === "custom" && !query.value.trim() }];
    }
    if (groupMode.value === "tag") {
      const map = new Map<string, Account[]>();
      const untagged: Account[] = [];
      for (const a of accs) {
        const tags = a.tags || [];
        if (tags.length === 0) {
          untagged.push(a);
          continue;
        }
        for (const t of tags) {
          const arr = map.get(t) || [];
          arr.push(a);
          map.set(t, arr);
        }
      }
      const out: AccountSection[] = Array.from(map.entries()).map(([tag, rows]) => ({
        key: `tag:${tag}`,
        label: tag,
        tag,
        rows,
        draggable: false
      }));
      if (untagged.length > 0) {
        out.push({ key: "system:untagged", label: labels.value.untagged, untagged: true, rows: untagged, draggable: false });
      }
      return out;
    }
    if (groupMode.value === "channel") {
      const map = new Map<string, Account[]>();
      for (const a of accs) {
        const channels =
          a.bindings && a.bindings.length > 0
            ? Array.from(new Set(a.bindings.map((b) => b.channel)))
            : [a.channel];
        for (const ch of channels) {
          const arr = map.get(ch) || [];
          arr.push(a);
          map.set(ch, arr);
        }
      }
      return Array.from(map.entries()).map(([ch, rows]) => ({
        key: `channel:${ch}`,
        label: ch,
        rows,
        draggable: false
      }));
    }
    const buckets: Record<string, Account[]> = {
      [labels.value.recent7d]: [],
      [labels.value.d8to30]: [],
      [labels.value.over30d]: []
    };
    const now = Date.now();
    for (const a of accs) {
      const ts = Date.parse((a.created_at || "").replace(" ", "T"));
      const days = Number.isNaN(ts) ? 0 : (now - ts) / 86400000;
      if (days <= 7) buckets[labels.value.recent7d].push(a);
      else if (days <= 30) buckets[labels.value.d8to30].push(a);
      else buckets[labels.value.over30d].push(a);
    }
    return Object.entries(buckets)
      .filter(([, rows]) => rows.length > 0)
      .map(([lbl, rows]) => ({ key: `time:${lbl}`, label: lbl, rows, draggable: false }));
  });

  const allTags = computed(() => {
    const set = new Set<string>();
    for (const a of accounts.value) for (const t of a.tags || []) set.add(t);
    return Array.from(set);
  });

  return { query, groupMode, sortMode, filtered, sections, allTags };
}

function sortList(list: Account[], mode: SortMode, insts: Map<string, RunningInstance>): Account[] {
  if (mode === "custom") return [...list];
  const copy = [...list];
  if (mode === "name") return copy.sort((a, b) => a.label.localeCompare(b.label));
  if (mode === "recent") return copy.sort((a, b) => (b.last_login_at || "").localeCompare(a.last_login_at || ""));
  return copy.sort((a, b) => {
    const ra = insts.has(a.id) ? 1 : 0;
    const rb = insts.has(b.id) ? 1 : 0;
    if (ra !== rb) return rb - ra;
    const sa = a.token_valid ? 2 : a.session_saved ? 1 : 0;
    const sb = b.token_valid ? 2 : b.session_saved ? 1 : 0;
    return sb - sa;
  });
}
