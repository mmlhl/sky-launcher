<!-- @summary 与玄夜设计体系一致的全宽网络连接、登录代理配置与加速隧道视图 -->
<script setup lang="ts">
import { ref, watch } from "vue";
import { Globe, Save, Shield } from "lucide-vue-next";
import type { AppConfig, TunnelStatus } from "../api/client";
import { useI18n } from "../i18n";

const props = defineProps<{
  tunnel: TunnelStatus | null;
  config: AppConfig | null;
  busy: boolean;
}>();

const emit = defineEmits<{
  (e: "save-patch", patch: Partial<AppConfig>): void;
}>();

const { t } = useI18n();
const proxyDraft = ref("");

// 与全局配置中的登录代理地址保持同步
watch(
  () => props.config?.oauth_proxy,
  (val) => {
    proxyDraft.value = val || "";
  },
  { immediate: true }
);
</script>

<template>
  <div style="max-width: 880px">
    <div class="dhead">
      <div>
        <p class="deyebrow">{{ t("nav.tunnel") }}</p>
        <div class="dtitle">
          <h3>{{ t("tunnel.title") }}</h3>
          <span class="pill" :class="tunnel?.ready ? 'ok' : 'exp'">
            <em class="dot" :class="tunnel?.ready ? 'ok' : 'bad'" />
            {{ tunnel?.ready ? t("status.ready") : t("status.notReady") }}
          </span>
        </div>
      </div>
    </div>

    <div class="card-group" style="margin-top: 24px">
      <h4 class="card-title">{{ t("tunnel.subtitle") }}</h4>
      <div class="card">
        <div class="srow">
          <div class="srow-meta">
            <div class="srow-title">
              <Globe :size="15" style="color: var(--acc)" />
              <span>{{ t("tunnel.providerLabel") }}</span>
            </div>
            <div class="srow-desc">{{ t("tunnel.readyDesc") }}</div>
          </div>
          <div class="srow-ctrl">
            <span class="pill ok">
              {{ tunnel?.provider === "noop" || !tunnel ? t("tunnel.directMode") : tunnel.provider }}
            </span>
          </div>
        </div>
      </div>
    </div>

    <!-- 自定义 OAuth 登录代理配置卡片 -->
    <div class="card-group" style="margin-top: 18px">
      <h4 class="card-title"><Shield :size="14" /><span>{{ t("settings.oauthProxy") }}</span></h4>
      <div class="card">
        <div class="srow" style="flex-direction: column; align-items: stretch; gap: 10px">
          <div class="srow-meta">
            <div class="srow-desc">{{ t("settings.oauthProxyDesc") }}</div>
          </div>
          <div class="srow-ctrl" style="width: 100%">
            <input
              v-model="proxyDraft"
              class="ctrl-inp"
              :placeholder="t('settings.oauthProxyPlaceholder')"
              @keyup.enter="emit('save-patch', { oauth_proxy: proxyDraft.trim() })"
            />
            <button
              type="button"
              class="ctrl-btn"
              :disabled="busy"
              @click="emit('save-patch', { oauth_proxy: proxyDraft.trim() })"
            >
              <Save :size="13" /><span>{{ t("actions.save") }}</span>
            </button>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.card-title {
  display: flex;
  align-items: center;
  gap: 6px;
}
</style>
