<!-- @summary 统一毛玻璃暗色账号添加与备用渠道绑定弹层（支持双列渠道网格与网页/协议双路线切换） -->
<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { Globe, QrCode, X } from "lucide-vue-next";
import type { AuthChannelCapability, AuthRouteDescriptor, AuthRouteKind } from "../api/client";
import { useI18n } from "../i18n";
import ChannelIcon from "../components/ChannelIcon.vue";

const props = defineProps<{
  show: boolean;
  busy: boolean;
  mode?: "add" | "bind";
  boundChannels?: string[];
  linkedChannels?: string[];
  capabilities?: AuthChannelCapability[];
}>();

const emit = defineEmits<{
  (e: "update:show", v: boolean): void;
  (e: "submit", channel: string, route: AuthRouteKind): void;
}>();

const { t } = useI18n();
const channel = ref("Google");
const selectedRoute = ref<AuthRouteKind>("web");
const channels = ["Steam", "Huawei", "Google", "Apple", "Facebook", "Nintendo", "Sony", "Twitch"];

function getCapability(ch: string): AuthChannelCapability {
  const found = props.capabilities?.find((c) => c.channel === ch);
  if (found && found.routes?.length) return found;
  if (ch === "Steam") {
    return {
      channel: ch,
      default_route: "protocol",
      routes: [{ route: "protocol", protocol_kind: "qr", recommended: true, available: true }]
    };
  }
  return {
    channel: ch,
    default_route: "web",
    routes: [{ route: "web", recommended: true, available: true }]
  };
}

function hasProtocolRoute(ch: string): boolean {
  return getCapability(ch).routes.some((r) => r.route === "protocol" && r.available);
}

const availableRoutes = computed<AuthRouteDescriptor[]>(() => {
  if (!channel.value) return [];
  const list = getCapability(channel.value).routes.filter((r) => r.available);
  return list.length > 0 ? list : [{ route: "web", recommended: true, available: true }];
});

function syncDefaultRoute(ch: string) {
  if (!ch) {
    selectedRoute.value = "web";
    return;
  }
  const cap = getCapability(ch);
  const avail = cap.routes.filter((r) => r.available);
  if (avail.some((r) => r.route === cap.default_route)) {
    selectedRoute.value = cap.default_route;
  } else if (avail.length > 0) {
    selectedRoute.value = avail[0].route;
  } else {
    selectedRoute.value = "web";
  }
}

function isBound(ch: string): boolean {
  return props.mode === "bind" && (props.boundChannels || []).includes(ch);
}

function isCloudLinked(ch: string): boolean {
  return props.mode === "bind" && !isBound(ch) && (props.linkedChannels || []).includes(ch);
}

// 打开弹层时自动选中第一个可用渠道并同步其默认路线
function pickFirstAvailable() {
  const first = channels.find((ch) => !isBound(ch));
  channel.value = first || "";
  syncDefaultRoute(channel.value);
}

watch(channel, (ch) => {
  syncDefaultRoute(ch);
});

watch(() => props.show, (open) => {
  if (open) pickFirstAvailable();
});

function routeTitleKey(route: AuthRouteKind): string {
  return route === "protocol" ? "accounts.routeProtocolTitle" : "accounts.routeWebTitle";
}

function routeDescKey(route: AuthRouteKind): string {
  return route === "protocol" ? "accounts.routeProtocolDesc" : "accounts.routeWebDesc";
}

function close() {
  if (props.busy) return;
  emit("update:show", false);
}

function submit() {
  if (props.busy || !channel.value || isBound(channel.value)) return;
  emit("submit", channel.value, selectedRoute.value);
}

function onEsc(e: KeyboardEvent) {
  if (props.show && !props.busy && e.key === "Escape") close();
}

onMounted(() => window.addEventListener("keydown", onEsc));
onUnmounted(() => window.removeEventListener("keydown", onEsc));
</script>

<template>
  <div v-if="show" class="mask" @click.self="close">
    <div class="modal compact" role="dialog" aria-modal="true">
      <header class="mhead">
        <div class="mhead-title">
          <b>{{ mode === "bind" ? t("accounts.bindTitle") : t("accounts.addTitle") }}</b>
        </div>
        <button type="button" class="mclose" :disabled="busy" @click="close"><X :size="16" /></button>
      </header>
      <div class="content-pane" style="gap: 14px">
        <p class="subdesc">{{ mode === "bind" ? t("accounts.bindDesc") : t("accounts.addDesc") }}</p>
        <div class="field">
          <span class="field-lbl">{{ t("accounts.channelLabel") }}</span>
          <div class="ch-grid">
            <button
              v-for="ch in channels"
              :key="ch"
              type="button"
              class="ch-chip"
              :class="{ active: channel === ch }"
              :disabled="busy || isBound(ch)"
              @click="channel = ch"
            >
              <ChannelIcon :channel="ch" :size="16" tinted />
              <span class="ch-lbl">
                {{ ch }}<span v-if="hasProtocolRoute(ch)" class="ch-sub"> · {{ t("accounts.protocolQrTag") }}</span><span v-if="isCloudLinked(ch)" class="ch-sub"> · {{ t("accounts.cloudLinkedShort") }}</span>
              </span>
            </button>
          </div>
        </div>

        <!-- 登录路线选择区：多路线展示双路线分段选择器，单路线展示温和能力提示 -->
        <div v-if="channel" class="field">
          <template v-if="availableRoutes.length >= 2">
            <span class="field-lbl">{{ t("accounts.routeLabel") }}</span>
            <div class="route-list">
              <button
                v-for="item in availableRoutes"
                :key="item.route"
                type="button"
                class="route-opt"
                :class="{ active: selectedRoute === item.route }"
                :disabled="busy"
                @click="selectedRoute = item.route"
              >
                <div class="route-head">
                  <QrCode v-if="item.route === 'protocol'" :size="14" class="route-ico" />
                  <Globe v-else :size="14" class="route-ico" />
                  <span class="route-title">{{ t(routeTitleKey(item.route)) }}</span>
                  <span v-if="item.recommended" class="route-rec">{{ t("accounts.recommendedBadge") }}</span>
                </div>
                <p class="route-desc">{{ t(routeDescKey(item.route)) }}</p>
              </button>
            </div>
          </template>
          <p v-else class="route-single-hint">
            {{
              availableRoutes[0]?.route === "protocol"
                ? t("accounts.routeProtocolOnlyHint")
                : t("accounts.routeWebOnlyHint")
            }}
          </p>
        </div>

        <p v-if="busy" class="oauth-hint">{{ t("accounts.waitingOAuth") }}</p>
      </div>
      <footer class="mfoot">
        <button type="button" class="ctrl-btn" :disabled="busy" @click="close">{{ t("actions.cancel") }}</button>
        <button type="button" class="primary-btn" :disabled="busy || !channel" @click="submit">
          {{ mode === "bind" ? t("actions.add") : t("actions.login") }}
        </button>
      </footer>
    </div>
  </div>
</template>

<style scoped>
.subdesc { margin: 0; font-size: 12.5px; color: var(--dim); line-height: 1.5; }
.field { display: flex; flex-direction: column; gap: 6px; }
.field-lbl { font-size: 12px; color: var(--dim); }
.ch-grid { display: grid; grid-template-columns: repeat(2, 1fr); gap: 8px; }
.ch-chip {
  display: inline-flex; align-items: center; justify-content: center; gap: 7px; padding: 0 10px; min-width: 0;
  height: 36px; border-radius: 9px; border: 1px solid var(--line); background: rgba(255, 255, 255, 0.025);
  color: var(--dim); font-family: inherit; font-size: 13px; font-weight: 500; cursor: pointer; transition: all 0.14s ease-out;
}
.ch-lbl { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.ch-chip:hover:not(:disabled) { border-color: var(--line2); color: var(--tx); }
.ch-chip.active { border-color: rgba(216, 180, 124, 0.55); background: rgba(216, 180, 124, 0.14); color: var(--acc-text); font-weight: 600; }
.ch-chip:disabled { opacity: 0.4; cursor: default; }
.ch-sub { font-size: 11px; font-weight: 400; color: var(--faint); }
.route-list { display: flex; flex-direction: column; gap: 8px; }
.route-opt {
  display: flex; flex-direction: column; gap: 4px; padding: 10px 12px; border-radius: 10px;
  border: 1px solid var(--line); background: rgba(255, 255, 255, 0.025);
  color: var(--dim); text-align: left; font-family: inherit; cursor: pointer; transition: all 0.14s ease-out;
}
.route-opt:hover:not(:disabled) { border-color: var(--line2); color: var(--tx); }
.route-opt.active { border-color: rgba(216, 180, 124, 0.55); background: rgba(216, 180, 124, 0.12); color: var(--tx); }
.route-opt:disabled { opacity: 0.45; cursor: default; }
.route-head { display: flex; align-items: center; gap: 7px; }
.route-ico { flex: none; color: var(--faint); }
.route-opt.active .route-ico { color: var(--acc-text); }
.route-title { font-size: 13px; font-weight: 600; color: var(--tx); }
.route-opt.active .route-title { color: var(--acc-text); }
.route-rec {
  padding: 1px 6px; border-radius: 999px; font-size: 10.5px; font-weight: 500;
  color: var(--acc-text); background: rgba(216, 180, 124, 0.16); border: 1px solid rgba(216, 180, 124, 0.3);
}
.route-desc { margin: 0; font-size: 11.5px; color: var(--dim); line-height: 1.45; padding-left: 21px; }
.route-single-hint { margin: 2px 0 0; font-size: 11.5px; color: var(--faint); line-height: 1.45; }
.oauth-hint { margin: 0; font-size: 12px; color: var(--acc-text); line-height: 1.4; }
</style>
