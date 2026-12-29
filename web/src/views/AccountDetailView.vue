<!-- @summary 1:1 复刻国服账号详情页（细线信息表、内联标签编辑、可折叠更多信息、绿底运行客户端卡） -->
<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { ChevronDown, ExternalLink, Layers, LayoutGrid, Minimize2, Monitor, PanelLeft, Play, Plus, RefreshCw, SlidersHorizontal, Square, Tag, Trash2, AlertTriangle, X } from "lucide-vue-next";
import { NPopconfirm } from "naive-ui";
import { createAccountShortcut, type Account, type AccountPatch, type AppConfig, type RunningInstance } from "../api/client";
import { useI18n } from "../i18n";
import { useMask } from "../composables/useMask";
import { useToast } from "../composables/useToast";
import ChannelIcon from "../components/ChannelIcon.vue";

const props = defineProps<{
  accountId: string;
  account: Account | null;
  allTags: string[];
  instance: RunningInstance | null;
  instances: RunningInstance[];
  config: AppConfig | null;
  busy: boolean;
  wallOpen?: boolean;
  canStopInstance: (inst: RunningInstance) => boolean;
}>();

const emit = defineEmits<{
  (e: "launch", id: string): void;
  (e: "login", id: string, channel?: string): void;
  (e: "stop", id: string): void;
  (e: "delete", id: string): void;
  (e: "open-settings"): void;
  (e: "open-app-settings"): void;
  (e: "open-bind"): void;
  (e: "sync-links", id: string): void;
  (e: "authorize-linked", id: string, channel: string): void;
  (e: "set-primary", id: string, channel: string): void;
  (e: "remove-binding", id: string, channel: string): void;
  (e: "merge-account", targetId: string, sourceId: string): void;
  (e: "update-tags", id: string, patch: AccountPatch): void;
  (e: "arrange", mode: string): void;
  (e: "toggle-small-window"): void;
  (e: "toggle-wall"): void;
}>();

const { t } = useI18n();
const { maskText, maskId } = useMask();
const toast = useToast();
const detailOpen = ref(false);
const tagDraft = ref("");
const tagComposing = ref(false);
const creatingShortcut = ref(false);

async function onCreateShortcut() {
  const id = props.account?.id || props.accountId;
  if (!id || creatingShortcut.value) return;
  creatingShortcut.value = true;
  try {
    const res = await createAccountShortcut(id);
    toast.success(t("shortcut.createdOk", { name: res.name, path: res.path }));
  } catch (err) {
    toast.error((err as Error).message);
  } finally {
    creatingShortcut.value = false;
  }
}

watch(() => props.accountId, () => {
  tagDraft.value = "";
  tagComposing.value = false;
});

const isCurrentSteam = computed(() => props.accountId === "steam-current");
const titleText = computed(() => (isCurrentSteam.value ? t("steam.currentAccount") : maskText(props.account?.label || "")));
const needsLogin = computed(() => !isCurrentSteam.value && props.account !== null && !props.account.token_valid && !props.account.session_saved);
const authorizedCount = computed(() => (props.account?.bindings || []).filter((b) => b.authorized).length);

const strategyDesc = computed(() => {
  const cfg = props.config;
  if (isCurrentSteam.value) return cfg?.steam_running ? t("steam.nativeReadyDesc") : t("steam.notRunningDesc");
  if (cfg?.steam_mode === "native" || (cfg?.steam_mode === "auto" && cfg?.steam_logged_in)) return t("steam.modeNativeDesc");
  return t("steam.modeStubDesc");
});

function formatQualityMode(mode: string): string {
  switch (mode) {
    case "LowPower":
      return t("prefs.qualityLowPower");
    case "Default":
      return t("prefs.qualityDefault");
    case "HighQuality":
    case "High":
      return t("prefs.qualityHigh");
    case "Presentation":
      return t("prefs.qualityPresentation");
    default:
      return mode;
  }
}

const prefsSummaryText = computed(() => {
  const a = props.account;
  if (!a) return "";
  const parts: string[] = [];
  if (a.display_mode === "window") parts.push(t("prefs.displayWindow"));
  if (a.display_mode === "fullscreen") parts.push(t("prefs.displayFullscreen"));
  if (a.quality_mode) parts.push(formatQualityMode(a.quality_mode));
  if (a.quality_fps) parts.push(`${a.quality_fps} FPS`);
  if (a.auto_enter_mode === "on") parts.push(`${t("prefs.autoEnter")}: ${t("prefs.autoEnterOn")}`);
  if (a.auto_enter_mode === "off") parts.push(`${t("prefs.autoEnter")}: ${t("prefs.autoEnterOff")}`);
  return parts.length > 0 ? parts.join(" · ") : t("accounts.prefsFollow");
});

const tagSuggestions = computed(() => {
  const cur = props.account?.tags || [];
  if (cur.length >= 8) return [];
  const q = tagDraft.value.trim().toLowerCase();
  return props.allTags.filter((tg) => !cur.includes(tg) && (!q || tg.toLowerCase().includes(q))).slice(0, 5);
});

function addTag(val?: string) {
  const acc = props.account;
  if (!acc) return;
  const clean = (val ?? tagDraft.value).trim().slice(0, 16);
  const cur = acc.tags || [];
  if (!clean || cur.includes(clean) || cur.length >= 8) return;
  if (!val) tagDraft.value = "";
  emit("update-tags", acc.id, { tags: [...cur, clean] });
}

function removeTag(tg: string) {
  const acc = props.account;
  if (!acc) return;
  emit("update-tags", acc.id, { tags: (acc.tags || []).filter((x) => x !== tg) });
}

function onTagEnter(e: KeyboardEvent) {
  if (e.isComposing || e.keyCode === 229) return;
  e.preventDefault();
  addTag();
}

function localizeStatus(status: string): string {
  if (status === "starting" || status === "connected" || status === "native" || status === "hooked") {
    return t(`instanceStatus.${status}`);
  }
  return status;
}
</script>

<template>
  <div>
    <div class="dhead">
      <div>
        <p class="deyebrow">
          <ChannelIcon
            v-if="isCurrentSteam || account?.channel"
            :channel="isCurrentSteam ? 'Steam' : (account?.channel || '')"
            :size="13"
            tinted
          />
          <span>{{ isCurrentSteam ? "Steam" : account?.channel }}</span>
        </p>
        <div class="dtitle">
          <h3>{{ titleText }}</h3>
          <button v-if="!isCurrentSteam && account" class="ico" :title="t('accounts.editAccount')" @click="emit('open-settings')">
            <SlidersHorizontal />
          </button>
          <span v-if="instance" class="pill live"><em class="dot ok live" />{{ localizeStatus(instance.status) }}</span>
          <template v-else-if="isCurrentSteam">
            <span v-if="config?.steam_running && config?.steam_logged_in" class="pill ok"><em class="dot ok" />{{ t("steam.statusLoggedIn") }}</span>
            <span v-else-if="config?.steam_running && !config?.steam_logged_in" class="pill warm"><em class="dot warm" />{{ t("steam.statusRunningNoUser") }}</span>
            <span v-else class="pill exp"><em class="dot bad" />{{ t("steam.statusStopped") }}</span>
          </template>
          <span v-else-if="account?.token_valid" class="pill ok"><em class="dot ok" />{{ t("accounts.tokenReady") }}</span>
          <span v-else-if="account?.session_saved" class="pill warm"><em class="dot warm" />{{ t("accounts.sessionReady") }}</span>
          <span v-else class="pill exp"><em class="dot bad" />{{ t("accounts.tokenNeeded") }}</span>
        </div>
      </div>
      <button
        v-if="isCurrentSteam || account"
        type="button"
        class="ctrl-btn"
        :title="t('shortcut.accountBtn')"
        :disabled="busy || creatingShortcut"
        @click="onCreateShortcut"
      >
        <ExternalLink :size="13" /><span>{{ t("shortcut.accountBtn") }}</span>
      </button>
    </div>

    <div v-if="config && !config.game_valid" class="warn-banner standalone">
      <AlertTriangle :size="15" />
      <span style="flex: 1">{{ t("overview.gameInvalid") }}</span>
      <button class="ctrl-btn" @click="emit('open-app-settings')">{{ t("overview.configureNow") }}</button>
    </div>

    <!-- 与本机当前 Steam 同号温和提示 -->
    <div v-if="!isCurrentSteam && account?.matches_current_steam" class="warn-banner standalone">
      <AlertTriangle :size="15" />
      <span style="flex: 1">{{ t("steam.sameAsCurrentHint") }}</span>
    </div>

    <!-- 同游戏 UUID 重复账号合并提示 -->
    <div
      v-for="dup in (!isCurrentSteam && account?.duplicates) || []"
      :key="dup.id"
      class="warn-banner standalone"
    >
      <AlertTriangle :size="15" />
      <span style="flex: 1">{{ t("accounts.duplicateTitle", { name: maskText(dup.label) }) }}</span>
      <button class="ctrl-btn" :disabled="busy" @click="emit('merge-account', account!.id, dup.id)">
        {{ t("accounts.mergeAction") }}
      </button>
    </div>

    <div class="dinfo">
      <template v-if="!isCurrentSteam && account">
        <div><span>ID</span><b class="mono">{{ maskId(account.id) }}</b></div>
        <div><span>{{ t("accounts.createdAt") }}</span><b class="mono">{{ account.created_at || "—" }}</b></div>
        <div><span>{{ t("accounts.lastLogin") }}</span><b class="mono">{{ account.last_login_at || "—" }}</b></div>
        <div><span>{{ t("accounts.prefsSummary") }}</span><b>{{ prefsSummaryText }}</b></div>
      </template>
      <template v-else>
        <div>
          <span>{{ t("steam.localStatus") }}</span>
          <b>{{
            config?.steam_running
              ? config?.steam_logged_in
                ? t("steam.statusLoggedIn")
                : t("steam.statusRunningNoUser")
              : t("steam.statusStopped")
          }}</b>
        </div>
        <div><span>{{ t("settings.steamModeLabel") }}</span><b>{{ strategyDesc }}</b></div>
      </template>
    </div>

    <!-- 多渠道登录方式与云端关联渠道管理卡片 -->
    <div v-if="!isCurrentSteam && account" class="dsection">
      <div style="display: flex; align-items: center; justify-content: space-between; margin: 20px 0 8px">
        <p class="dseclabel tight" style="margin: 0">{{ t("accounts.bindingsTitle") }}</p>
        <div style="display: flex; align-items: center; gap: 8px">
          <button type="button" class="ctrl-btn" :disabled="busy" @click="emit('sync-links', account.id)">
            <RefreshCw :size="13" />{{ t("accounts.syncLinks") }}
          </button>
          <button type="button" class="ctrl-btn" :disabled="busy" @click="emit('open-bind')">
            <Plus :size="13" />{{ t("accounts.addBinding") }}
          </button>
        </div>
      </div>
      <div class="card">
        <div v-for="b in account.bindings || []" :key="b.channel" class="srow srow-wrap">
          <div class="srow-meta">
            <div class="srow-title">
              <ChannelIcon :channel="b.channel" :size="15" tinted />
              <span>{{ b.channel }}</span>
              <template v-if="b.authorized">
                <span v-if="b.channel === account.channel" class="pill ok">{{ t("accounts.primaryBadge") }}</span>
                <span v-if="b.auth_route === 'protocol'" class="pill muted">{{ t("accounts.protocolRouteBadge") }}</span>
                <span v-if="b.token_valid" class="pill ok">
                  <em class="dot ok" />
                  {{ `${t("accounts.tokenReady")}${b.token_valid_until ? ` (${b.token_valid_until})` : ""}` }}
                </span>
                <span v-else-if="b.session_saved" class="pill warm">
                  <em class="dot warm" />
                  {{ t("accounts.sessionSavedBadge") }}
                </span>
                <span v-else class="pill exp">
                  <em class="dot bad" />
                  {{ t("accounts.tokenNeeded") }}
                </span>
              </template>
              <span v-else class="pill muted">{{ t("accounts.cloudLinkedBadge") }}</span>
            </div>
            <div class="srow-desc">
              {{ (b.alias ? maskText(b.alias) : "") || maskId(b.player_id) || "—" }}
            </div>
            <div v-if="b.authorized && b.last_error" class="srow-desc" style="color: var(--bad)">
              {{ b.last_error }}
            </div>
          </div>
          <div class="srow-ctrl">
            <template v-if="b.authorized">
              <button
                v-if="b.channel !== account.channel"
                type="button"
                class="ctrl-btn"
                :disabled="busy"
                @click="emit('set-primary', account.id, b.channel)"
              >
                {{ t("accounts.setPrimary") }}
              </button>
              <button
                type="button"
                class="ctrl-btn"
                :disabled="busy"
                @click="emit('login', account.id, b.channel)"
              >
                {{ t("accounts.relogin") }}
              </button>
              <n-popconfirm
                v-if="authorizedCount > 1"
                :positive-text="t('actions.confirm')"
                :negative-text="t('actions.cancel')"
                @positive-click="emit('remove-binding', account.id, b.channel)"
              >
                <template #trigger>
                  <button type="button" class="ctrl-btn danger" :disabled="busy">{{ t("accounts.removeBinding") }}</button>
                </template>
                {{ t("accounts.removeBindingConfirm", { ch: b.channel }) }}
              </n-popconfirm>
            </template>
            <template v-else>
              <button
                type="button"
                class="ctrl-btn accent"
                :disabled="busy"
                @click="emit('authorize-linked', account.id, b.channel)"
              >
                {{ t("accounts.authorizeLocal") }}
              </button>
            </template>
          </div>
        </div>
      </div>
    </div>

    <!-- 内联标签编辑器（与国服结构一致） -->
    <div v-if="!isCurrentSteam && account" class="dsection">
      <div class="tagheading">
        <p class="dseclabel tight tag-title">
          <Tag :size="12" class="tag-title-ico" />{{ t("accounts.tags") }} <span>{{ (account.tags || []).length }}/8</span>
        </p>
      </div>
      <div class="tagrow">
        <span v-for="tg in account.tags || []" :key="tg" class="tagpick">
          <span>{{ tg }}</span>
          <button type="button" class="x" @click="removeTag(tg)"><X :size="11" /></button>
        </span>
        <span v-if="!(account.tags || []).length" class="tag-empty">{{ t("accounts.tagEmpty") }}</span>
      </div>
      <form class="tagadd" @submit.prevent="!tagComposing && addTag()">
        <input
          v-model="tagDraft"
          class="tagin"
          :maxlength="16"
          :placeholder="(account.tags || []).length >= 8 ? t('accounts.tagFull') : t('accounts.tagPlaceholder')"
          :disabled="(account.tags || []).length >= 8"
          @compositionstart="tagComposing = true"
          @compositionend="tagComposing = false"
          @keydown.enter="onTagEnter"
        />
        <button class="tagaddbtn" type="submit" :disabled="(account.tags || []).length >= 8 || !tagDraft.trim()">
          <Plus />{{ t("actions.add") }}
        </button>
      </form>
      <div v-if="tagSuggestions.length" class="tagsuggestions">
        <span>{{ t("accounts.tagSuggestions") }}</span>
        <button v-for="tg in tagSuggestions" :key="tg" type="button" @click="addTag(tg)">{{ tg }}</button>
      </div>
      <p class="regionnote">{{ t("accounts.tagRule") }}</p>
    </div>

    <!-- 折叠「更多信息」 -->
    <template v-if="!isCurrentSteam && account">
      <button class="dmore" :aria-expanded="detailOpen" @click="detailOpen = !detailOpen">
        {{ detailOpen ? t("accounts.lessInfo") : t("accounts.moreInfo") }}
        <ChevronDown class="chev" :class="{ open: detailOpen }" />
      </button>
      <template v-if="detailOpen">
        <div class="dinfo second">
          <div v-if="account.tgc_uuid"><span>TGC UUID</span><b class="mono">{{ maskId(account.tgc_uuid) }}</b></div>
          <div><span>{{ t("accounts.tokenExpiry") }}</span><b class="mono">{{ account.token_valid_until || "—" }}</b></div>
          <div><span>{{ t("settings.steamModeLabel") }}</span><b>{{ strategyDesc }}</b></div>
        </div>
        <p v-if="account.last_error" class="derr">{{ t("accounts.lastError") }}：{{ account.last_error }}</p>
      </template>
    </template>

    <!-- 主操作按钮组 -->
    <div class="dacts">
      <button v-if="instance" class="btn" :disabled="!canStopInstance(instance)" @click="emit('stop', accountId)">
        <Square />{{ t("actions.stop") }}
      </button>
      <template v-else-if="needsLogin">
        <button class="btn primary" :disabled="busy" @click="emit('login', accountId)">
          <RefreshCw />{{ t("actions.login") }}
        </button>
        <button class="btn" :disabled="busy || !config?.game_valid" @click="emit('launch', accountId)">
          <Play />{{ t("actions.launch") }}
        </button>
      </template>
      <template v-else>
        <button class="btn primary" :disabled="busy || !config?.game_valid" @click="emit('launch', accountId)">
          <Play />{{ t("actions.launch") }}
        </button>
        <button v-if="!isCurrentSteam" class="btn" :disabled="busy" @click="emit('login', accountId)">
          <RefreshCw />{{ t("actions.login") }}
        </button>
      </template>

      <n-popconfirm
        v-if="!isCurrentSteam && account"
        :positive-text="t('actions.confirm')"
        :negative-text="t('actions.cancel')"
        @positive-click="emit('delete', accountId)"
      >
        <template #trigger>
          <button class="btn danger" :disabled="busy"><Trash2 />{{ t("actions.delete") }}</button>
        </template>
        {{ t("accounts.deleteConfirm", { name: maskText(account.label) }) }}
      </n-popconfirm>
    </div>

    <!-- 运行中的客户端（与国服一致展示全部活跃实例） -->
    <div class="drun-head">
      <p class="dseclabel">{{ t("overview.runningInstances") }}</p>
      <div v-if="instances.length >= 1" class="drun-actions">
        <button
          type="button"
          class="ctrl-btn wall-toggle"
          :class="{ 'is-on': Boolean(wallOpen) }"
          :aria-pressed="Boolean(wallOpen)"
          :title="t('overview.wallToggleDesc')"
          :disabled="busy"
          @click="emit('toggle-wall')"
        >
          <Monitor :size="13" /><span>{{ t("overview.wallToggle") }}</span>
        </button>
        <template v-if="instances.length >= 2">
          <button
            type="button"
            class="ctrl-btn small-win-toggle"
            :class="{ 'is-on': Boolean(config?.small_window) }"
            :aria-pressed="Boolean(config?.small_window)"
            :title="t('settings.smallWindowDesc')"
            :disabled="busy"
            @click="emit('toggle-small-window')"
          >
            <Minimize2 :size="13" /><span>{{ t("actions.smallWindowToggle") }}</span>
          </button>
          <button type="button" class="ctrl-btn" :disabled="busy" @click="emit('arrange', 'tile')">
            <LayoutGrid :size="13" /><span>{{ t("overview.arrangeTile") }}</span>
          </button>
          <button type="button" class="ctrl-btn" :disabled="busy" @click="emit('arrange', 'focus')">
            <PanelLeft :size="13" /><span>{{ t("actions.arrangeFocus") }}</span>
          </button>
          <button type="button" class="ctrl-btn" :disabled="busy" @click="emit('arrange', 'cascade')">
            <Layers :size="13" /><span>{{ t("overview.arrangeCascade") }}</span>
          </button>
        </template>
      </div>
    </div>
    <p v-if="!instances.length" class="dnone">{{ t("overview.noRunning") }}</p>
    <div v-for="inst in instances" :key="inst.instance_id" class="drun">
      <span class="dot ok live" />
      <span class="ltxt">
        <b>{{ maskText(inst.label || inst.instance_id) }}</b>
        <i>
          <ChannelIcon :channel="inst.channel" :size="13" />
          <span>{{ inst.channel }} · {{ localizeStatus(inst.status) }} · {{ t("overview.pidLabel") }} {{ inst.pid }}</span>
        </i>
      </span>
      <button class="btn sm" :disabled="!canStopInstance(inst)" @click="emit('stop', inst.instance_id)">
        <Square />{{ t("actions.stop") }}
      </button>
    </div>
  </div>
</template>

<style scoped>
.dhead {
  position: sticky;
  top: 0;
  z-index: 6;
  background: var(--bg);
  padding-top: 8px;
  padding-bottom: 10px;
  border-bottom: 1px solid color-mix(in srgb, var(--line) 65%, transparent);
}

.deyebrow {
  display: flex;
  align-items: center;
  gap: 6px;
}

.tag-title {
  display: inline-flex;
  align-items: center;
  gap: 5px;
}

.tag-title-ico {
  color: var(--faint);
  flex: none;
}

.tag-title > span {
  margin-left: 1px;
}

.tagpick .x {
  display: inline-grid;
  place-items: center;
  padding: 0;
}

.drun i {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  flex-wrap: wrap;
}

.drun-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 12px;
  margin-top: 34px;
}

.drun-head .dseclabel {
  margin: 0;
}

.drun-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.drun-actions .ctrl-btn {
  height: 26px;
  padding: 0 9px;
  font-size: 11.5px;
}

.ctrl-btn.small-win-toggle,
.ctrl-btn.wall-toggle {
  border-radius: 999px;
}

.ctrl-btn.small-win-toggle.is-on,
.ctrl-btn.wall-toggle.is-on {
  border-color: color-mix(in srgb, var(--acc) 55%, transparent);
  background: color-mix(in srgb, var(--acc) 18%, transparent);
  color: var(--acc-text);
}

.ctrl-btn.small-win-toggle.is-on:hover:not(:disabled),
.ctrl-btn.wall-toggle.is-on:hover:not(:disabled) {
  border-color: color-mix(in srgb, var(--acc) 78%, transparent);
  background: color-mix(in srgb, var(--acc) 26%, transparent);
}
</style>
