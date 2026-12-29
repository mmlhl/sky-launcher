<!-- @summary 1:1 复刻国服 ConsoleShell 左侧账号列表（四视图、排序菜单、hover 勾选、指针拖拽让位动画） -->
<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, toRef } from "vue";
import { ArrowUpDown, Check, ChevronDown, Eye, EyeOff, GripVertical, Plus, Search, X } from "lucide-vue-next";
import type { ShellState } from "../../contract";
import type { Account, RunningInstance } from "../../../api/client";
import { useI18n } from "../../../i18n";
import { useAccountList, type AccountSection, type GroupMode, type SortMode } from "../../../composables/useAccountList";
import { usePointerDrag } from "../../../composables/usePointerDrag";
import { useMask } from "../../../composables/useMask";
import ChannelIcon from "../../../components/ChannelIcon.vue";

const props = defineProps<{ state: ShellState; width: number }>();
const emit = defineEmits<{
  (e: "select-account", id: string): void;
  (e: "toggle-check", id: string): void;
  (e: "set-checked", ids: string[]): void;
  (e: "open-add"): void;
  (e: "reorder-accounts", ids: string[]): void;
  (e: "toggle-mask"): void;
}>();

const { t } = useI18n();
const { maskText } = useMask();

const instanceMap = computed(() => {
  const m = new Map<string, RunningInstance>();
  for (const i of props.state.instances) m.set(i.instance_id, i);
  return m;
});

const listLabels = computed(() => ({
  untagged: t("accounts.untagged"),
  recent7d: t("accounts.timeRecent7d"),
  d8to30: t("accounts.time8to30d"),
  over30d: t("accounts.timeOver30d")
}));

const { query, groupMode, sortMode, filtered, sections } = useAccountList(
  toRef(() => props.state.accounts),
  instanceMap,
  listLabels
);

const listScroll = ref<HTMLElement | null>(null);
const { draggingId, dragSec, onRowPointerDown, rowsOf, isSuppressedClick } = usePointerDrag(
  listScroll,
  () => props.state.accounts.map((a) => a.id),
  (nextIds) => emit("reorder-accounts", nextIds)
);

const sortOpen = ref(false);
const collapsed = ref<string[]>([]);

const viewTabs: { k: GroupMode; key: string }[] = [
  { k: "flat", key: "accounts.groupFlat" },
  { k: "tag", key: "accounts.groupTag" },
  { k: "channel", key: "accounts.groupChannel" },
  { k: "time", key: "accounts.groupTime" }
];

const sorts: { k: SortMode; key: string }[] = [
  { k: "custom", key: "accounts.sortCustom" },
  { k: "name", key: "accounts.sortName" },
  { k: "recent", key: "accounts.sortRecent" },
  { k: "running", key: "accounts.sortRunning" }
];

const sortLabel = computed(() => {
  if (groupMode.value !== "flat") {
    return t(`accounts.group${groupMode.value[0].toUpperCase()}${groupMode.value.slice(1)}`);
  }
  const hit = sorts.find((s) => s.k === sortMode.value);
  return hit ? t(hit.key) : "";
});

const listHint = computed(() => {
  if (query.value.trim()) {
    return t("accounts.hintSearch", { m: filtered.value.length, n: props.state.accounts.length });
  }
  if (groupMode.value === "tag") return t("accounts.hintMultiTag");
  if (groupMode.value !== "flat") return t("accounts.hintGroup");
  return sortMode.value === "custom" ? t("accounts.hintDrag") : t("accounts.hintSort");
});

function closeSort() { sortOpen.value = false; }
async function openSort() {
  if (groupMode.value !== "flat") return;
  sortOpen.value = !sortOpen.value;
  if (sortOpen.value) {
    await nextTick();
    document.querySelector<HTMLButtonElement>(".sortmenu button.on")?.focus();
  }
}

function toggleSection(key: string) {
  if (collapsed.value.includes(key)) collapsed.value = collapsed.value.filter((k) => k !== key);
  else collapsed.value = [...collapsed.value, key];
}

function sectionSelected(sec: AccountSection) {
  return sec.rows.filter((a) => props.state.checkedIds.includes(a.id)).length;
}
function secSelectedAll(sec: AccountSection) {
  return sec.rows.length > 0 && sectionSelected(sec) === sec.rows.length;
}
function toggleSelectSec(sec: AccountSection) {
  const cur = new Set(props.state.checkedIds);
  const all = secSelectedAll(sec);
  for (const a of sec.rows) {
    if (all) cur.delete(a.id);
    else cur.add(a.id);
  }
  emit("set-checked", Array.from(cur));
}

function selectRow(id: string) {
  if (!isSuppressedClick()) emit("select-account", id);
}

function tagsOf(a: Account, sec: AccountSection) {
  return sec.tag ? (a.tags || []).filter((tg) => tg !== sec.tag) : a.tags || [];
}

function authorizedCount(a: Account): number {
  return (a.bindings || []).filter((b) => b.authorized).length;
}

function totalChannelsCount(a: Account): number {
  return (a.bindings || []).length;
}

function bindingsTooltip(a: Account): string {
  const list = a.bindings || [];
  if (!list.length) return a.channel;
  return list
    .map((b) => (b.authorized ? b.channel : `${b.channel} (${t("accounts.cloudLinkedShort")})`))
    .join(" · ");
}

function moveAccount(sec: AccountSection, id: string, delta: number) {
  if (!sec.draggable || sec.rows.length <= 1) return;
  const ids = sec.rows.map((r) => r.id);
  const at = ids.indexOf(id);
  const to = at + delta;
  if (to < 0 || to >= ids.length) return;
  [ids[at], ids[to]] = [ids[to], ids[at]];
  emit("reorder-accounts", ids);
}

onMounted(() => document.addEventListener("click", closeSort));
onUnmounted(() => document.removeEventListener("click", closeSort));
</script>

<template>
  <div class="list" :style="{ width: width + 'px' }">
    <div class="lhead">
      <span class="lname">{{ t("accounts.listTitle") }} <em>{{ state.accounts.length + 1 }}</em></span>
      <div class="sortwrap">
        <button
          class="sortbtn"
          :class="{ on: sortOpen }"
          :disabled="groupMode !== 'flat'"
          @click.stop="openSort"
        >
          <ArrowUpDown /><span>{{ sortLabel }}</span>
        </button>
        <div v-if="sortOpen && groupMode === 'flat'" class="sortmenu" role="menu">
          <button
            v-for="o in sorts"
            :key="o.k"
            :class="{ on: sortMode === o.k }"
            @click.stop="sortMode = o.k; sortOpen = false"
          >
            <span>{{ t(o.key) }}</span><Check v-if="sortMode === o.k" />
          </button>
        </div>
      </div>
      <button class="ico sm" :title="t('settings.maskToggle')" @click="emit('toggle-mask')">
        <EyeOff v-if="state.maskEnabled" :size="14" /><Eye v-else :size="14" />
      </button>
    </div>

    <div class="vseg" role="group">
      <button
        v-for="v in viewTabs"
        :key="v.k"
        class="vtab"
        :class="{ on: groupMode === v.k }"
        @click="groupMode = v.k; sortOpen = false"
      >
        {{ t(v.key) }}
      </button>
    </div>

    <div class="listsearch">
      <Search aria-hidden="true" />
      <input v-model="query" :placeholder="t('accounts.searchPlaceholder')" />
      <button v-if="query" class="searchclear" @click="query = ''"><X /></button>
    </div>
    <div class="listcontext"><span>{{ listHint }}</span></div>

    <div ref="listScroll" class="rows">
      <!-- 置顶当前 Steam 账号（与国服同款两行结构） -->
      <div
        class="lrow"
        :class="{ on: state.selectedAccountId === 'steam-current', picked: state.checkedIds.includes('steam-current') }"
        @click="selectRow('steam-current')"
      >
        <input
          class="sel"
          type="checkbox"
          :checked="state.checkedIds.includes('steam-current')"
          @click.stop
          @change="emit('toggle-check', 'steam-current')"
        />
        <span class="ltxt">
          <span class="l1">
            <b>{{ t("steam.currentAccount") }}</b>
            <span class="chips"><span class="tagchip steam-chip"><ChannelIcon channel="Steam" :size="14" tinted /><span>Steam</span></span></span>
          </span>
          <span class="l2">
            <span class="st">
              <em v-if="instanceMap.has('steam-current')" class="dot ok live" />
              <em v-else-if="state.config?.steam_running && state.config?.steam_logged_in" class="dot ok" />
              <em v-else-if="state.config?.steam_running && !state.config?.steam_logged_in" class="dot warm" />
              <em v-else class="dot" />
              <span v-if="instanceMap.has('steam-current')" class="sv run">{{ t("accounts.runningBadge") }}</span>
              <span v-else-if="state.config?.steam_running && state.config?.steam_logged_in" class="sv">{{ t("steam.statusLoggedIn") }}</span>
              <span v-else-if="state.config?.steam_running && !state.config?.steam_logged_in" class="sv warm">{{ t("steam.statusRunningNoUser") }}</span>
              <span v-else class="sv">{{ t("steam.statusStopped") }}</span>
            </span>
          </span>
        </span>
      </div>

      <!-- 渠道账号分组列表 -->
      <section v-for="sec in sections" :key="groupMode + sec.key" class="sect" :data-sec="sec.key">
        <div
          v-if="sec.label"
          class="shead"
          :class="{ allon: secSelectedAll(sec), partial: sectionSelected(sec) > 0 && !secSelectedAll(sec) }"
          @click="toggleSelectSec(sec)"
        >
          <button class="chevbtn" @click.stop="toggleSection(sec.key)">
            <ChevronDown class="chev" :class="{ closed: collapsed.includes(sec.key) }" />
          </button>
          <input
            class="section-check"
            type="checkbox"
            :checked="secSelectedAll(sec)"
            :indeterminate="sectionSelected(sec) > 0 && !secSelectedAll(sec)"
            @click.stop
            @change="toggleSelectSec(sec)"
          />
          <button class="sname" @click.stop="toggleSelectSec(sec)">{{ sec.label }}</button>
          <em>{{ sec.rows.length }}</em>
        </div>

        <TransitionGroup v-if="!collapsed.includes(sec.key)" name="rl" tag="div" class="rlist">
          <div
            v-for="a in rowsOf(sec)"
            :key="a.id"
            class="lrow"
            :class="{
              on: state.selectedAccountId === a.id,
              picked: state.checkedIds.includes(a.id),
              dragging: draggingId === a.id && dragSec === sec.key
            }"
            tabindex="0"
            @click="selectRow(a.id)"
            @keydown.enter.self.prevent="selectRow(a.id)"
            @keydown.space.self.prevent="emit('toggle-check', a.id)"
          >
            <input
              class="sel"
              type="checkbox"
              :checked="state.checkedIds.includes(a.id)"
              @click.stop
              @change="emit('toggle-check', a.id)"
            />
            <button
              v-if="sec.draggable && sec.rows.length > 1"
              class="rowgrip"
              @pointerdown="onRowPointerDown($event, sec, a.id)"
              @click.stop
              @keydown.alt.up.prevent.stop="moveAccount(sec, a.id, -1)"
              @keydown.alt.down.prevent.stop="moveAccount(sec, a.id, 1)"
            >
              <GripVertical />
            </button>
            <span class="ltxt">
              <span class="l1">
                <b>{{ maskText(a.label) }}</b>
                <span v-if="a.matches_current_steam || tagsOf(a, sec).length" class="chips">
                  <span
                    v-if="a.matches_current_steam"
                    class="tagchip steam-same"
                    :title="t('steam.sameAsCurrentHint')"
                  >{{ t("steam.sameAsCurrentBadge") }}</span>
                  <span v-for="tg in tagsOf(a, sec).slice(0, width < 330 ? 1 : 2)" :key="tg" class="tagchip">{{ tg }}</span>
                  <span v-if="tagsOf(a, sec).length > (width < 330 ? 1 : 2)" class="tagchip more">+{{ tagsOf(a, sec).length - (width < 330 ? 1 : 2) }}</span>
                </span>
              </span>
              <span class="l2">
                <span class="st">
                  <em v-if="instanceMap.has(a.id)" class="dot ok live" />
                  <em v-else-if="a.token_valid" class="dot ok" />
                  <em v-else-if="a.session_saved" class="dot warm" />
                  <em v-else class="dot bad" />
                  <span v-if="instanceMap.has(a.id)" class="sv run">{{ t("accounts.runningBadge") }}</span>
                  <span v-else-if="a.token_valid" class="sv">{{ t("accounts.tokenReady") }}</span>
                  <span v-else-if="a.session_saved" class="sv warm">{{ t("accounts.sessionReady") }}</span>
                  <span v-else class="sv exp">{{ t("accounts.tokenNeeded") }}</span>
                  <span
                    v-if="groupMode !== 'channel'"
                    class="st-ch"
                    :title="bindingsTooltip(a)"
                  >
                    <span aria-hidden="true">·</span>
                    <ChannelIcon :channel="a.channel" :size="12" />
                    <span class="st-ch-name">{{ a.channel }}<template v-if="authorizedCount(a) > 1"> +{{ authorizedCount(a) - 1 }}</template><template v-if="totalChannelsCount(a) > authorizedCount(a)"> ({{ authorizedCount(a) }}/{{ totalChannelsCount(a) }})</template></span>
                  </span>
                </span>
              </span>
            </span>
          </div>
        </TransitionGroup>
      </section>
    </div>

    <button class="ladd" @click="emit('open-add')"><Plus />{{ t("actions.addAccount") }}</button>
  </div>
</template>

<style scoped>
.lrow .sel {
  opacity: 0.36;
}

.lrow:hover .sel,
.lrow:focus-within .sel,
.lrow .sel:checked {
  opacity: 1;
}

.tagchip.steam-same {
  background: color-mix(in srgb, var(--acc) 16%, transparent);
  color: var(--acc-text);
}

.tagchip.steam-chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.st-ch {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  min-width: 0;
}

.st-ch-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
</style>
