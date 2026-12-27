<!-- @summary 启动后静默版本检测、更新完成回执提示与版本公告弹窗协调组件 -->
<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { Megaphone, Sparkles, Wrench, X } from "lucide-vue-next";
import {
  releaseAnnouncements,
  releaseCheck,
  updateReleaseState,
  type AppConfig,
  type ReleaseAnnouncement,
  type ReleaseLatest,
  type VersionChangelog
} from "../api/client";
import { useI18n } from "../i18n";
import { useToast } from "../composables/useToast";
import UpdateModal from "./UpdateModal.vue";

const props = defineProps<{
  config: AppConfig | null;
  enabled: boolean;
}>();

const emit = defineEmits<{
  "config-updated": [cfg: AppConfig];
}>();

const { t } = useI18n();
const toast = useToast();

const hasRun = ref(false);
const updateOpen = ref(false);
const updateLatest = ref<ReleaseLatest | null>(null);
const updateChangelogs = ref<VersionChangelog[]>([]);

const unreadAnnouncements = ref<ReleaseAnnouncement[]>([]);
const showAnnouncement = ref(false);
const acknowledging = ref(false);

const currentAnn = computed<ReleaseAnnouncement | null>(() => unreadAnnouncements.value[0] || null);
const maxAnnVersion = computed<number>(() =>
  unreadAnnouncements.value.reduce((max, item) => Math.max(max, item.version), 0)
);

function filterApplicableAnnouncements(
  list: ReleaseAnnouncement[],
  seenVersion: number,
  appBuild: number
): ReleaseAnnouncement[] {
  return list.filter((ann) => {
    if (ann.version <= seenVersion) return false;
    if (ann.type === "notification") return true;
    return ann.build_code == null || ann.build_code > appBuild;
  });
}

async function runStartupChecks(cfg: AppConfig) {
  const appBuild = cfg.app_build || 0;

  if (cfg.update_pending_build && appBuild > 0 && appBuild >= cfg.update_pending_build) {
    toast.success(t("update.updatedToast"));
    try {
      const nextCfg = await updateReleaseState({ pending_build: 0 });
      emit("config-updated", nextCfg);
    } catch {
      // 静默忽略状态回写失败
    }
  }

  const checkPromise =
    !cfg.is_dev_build && appBuild > 0
      ? releaseCheck(appBuild)
          .then((res) => {
            if (
              res.has_update &&
              res.latest &&
              res.latest.build > (cfg.update_dismissed_build || 0)
            ) {
              updateLatest.value = res.latest;
              updateChangelogs.value = res.changelogs || [];
              updateOpen.value = true;
            }
          })
          .catch(() => {
            // 启动静默检查失败不打扰用户
          })
      : Promise.resolve();

  const annPromise = releaseAnnouncements(cfg.release_ann_seen || 0)
    .then((list) => {
      const applicable = filterApplicableAnnouncements(
        Array.isArray(list) ? list : [],
        cfg.release_ann_seen || 0,
        appBuild
      );
      if (applicable.length > 0) {
        unreadAnnouncements.value = applicable;
        showAnnouncement.value = true;
      }
    })
    .catch(() => {
      // 启动公告拉取失败不打扰用户
    });

  await Promise.all([checkPromise, annPromise]);
}

async function onDismissVersion(build: number) {
  updateOpen.value = false;
  try {
    const nextCfg = await updateReleaseState({ dismissed_build: build });
    emit("config-updated", nextCfg);
  } catch {
    // 忽略异常
  }
}

async function onAcknowledgeAnnouncements() {
  if (acknowledging.value) return;
  const targetVer = maxAnnVersion.value;
  acknowledging.value = true;
  showAnnouncement.value = false;
  unreadAnnouncements.value = [];
  try {
    if (targetVer > 0) {
      const nextCfg = await updateReleaseState({ ann_seen: targetVer });
      emit("config-updated", nextCfg);
    }
  } catch {
    // 忽略异常
  } finally {
    acknowledging.value = false;
  }
}

function onEsc(e: KeyboardEvent) {
  if (!updateOpen.value && showAnnouncement.value && currentAnn.value && e.key === "Escape") {
    void onAcknowledgeAnnouncements();
  }
}

watch(
  () => [props.enabled, props.config] as const,
  ([enabled, cfg]) => {
    if (!enabled || !cfg || hasRun.value) return;
    hasRun.value = true;
    void runStartupChecks(cfg);
  },
  { immediate: true }
);

onMounted(() => window.addEventListener("keydown", onEsc));
onUnmounted(() => window.removeEventListener("keydown", onEsc));
</script>

<template>
  <UpdateModal
    :open="updateOpen"
    :latest="updateLatest"
    :changelogs="updateChangelogs"
    :current-version="config?.app_version"
    :current-build="config?.app_build"
    :allow-dismiss="!updateLatest?.force"
    @close="updateOpen = false"
    @dismiss="onDismissVersion"
  />

  <div
    v-if="!updateOpen && showAnnouncement && currentAnn"
    class="mask notice-mask"
    @click.self="onAcknowledgeAnnouncements"
  >
    <div class="modal compact notice-modal" role="dialog" aria-modal="true" aria-labelledby="notice-title">
      <header class="mhead">
        <div class="mhead-title">
          <Megaphone :size="15" class="notice-ico" />
          <b id="notice-title">{{ t("update.announcementTitle") }}</b>
        </div>
        <button type="button" class="mclose" :disabled="acknowledging" @click="onAcknowledgeAnnouncements">
          <X :size="16" />
        </button>
      </header>

      <div class="content-pane notice-body">
        <div v-for="ann in unreadAnnouncements" :key="ann.id" class="card notice-card">
          <div class="notice-card-head">
            <span class="notice-item-title">{{ ann.title }}</span>
            <span v-if="ann.created_at" class="notice-date">{{ ann.created_at.slice(0, 10) }}</span>
          </div>

          <p v-if="ann.content?.author_words" class="notice-words">
            {{ ann.content.author_words }}
          </p>

          <div v-if="ann.content?.updates?.length" class="notice-sec">
            <div class="notice-sec-title updates">
              <Sparkles :size="13" />
              <span>{{ t("update.announcementUpdates") }}</span>
            </div>
            <ul class="notice-list">
              <li v-for="(item, idx) in ann.content.updates" :key="`u-${idx}`">{{ item }}</li>
            </ul>
          </div>

          <div v-if="ann.content?.fixes?.length" class="notice-sec">
            <div class="notice-sec-title fixes">
              <Wrench :size="13" />
              <span>{{ t("update.announcementFixes") }}</span>
            </div>
            <ul class="notice-list">
              <li v-for="(item, idx) in ann.content.fixes" :key="`f-${idx}`">{{ item }}</li>
            </ul>
          </div>
        </div>
      </div>

      <footer class="mfoot">
        <button
          type="button"
          class="primary-btn"
          :disabled="acknowledging"
          @click="onAcknowledgeAnnouncements"
        >
          {{ t("update.announcementOk") }}
        </button>
      </footer>
    </div>
  </div>
</template>

<style scoped>
.notice-mask {
  z-index: 70;
}

.notice-modal {
  width: 500px;
}

.notice-ico {
  color: var(--acc-text);
  flex: none;
}

.notice-body {
  gap: 12px;
  padding: 16px 20px 18px;
}

.notice-card {
  padding: 14px 16px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.notice-card-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 10px;
}

.notice-item-title {
  font-size: 14px;
  font-weight: 600;
  color: var(--tx);
}

.notice-date {
  font-size: 11.5px;
  color: var(--faint);
  flex: none;
}

.notice-words {
  margin: 0;
  font-size: 12.5px;
  line-height: 1.6;
  color: var(--dim);
  white-space: pre-wrap;
}

.notice-sec {
  display: flex;
  flex-direction: column;
  gap: 5px;
}

.notice-sec-title {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  font-weight: 600;
}

.notice-sec-title.updates {
  color: var(--acc-text);
}

.notice-sec-title.fixes {
  color: var(--ok);
}

.notice-list {
  margin: 0;
  padding-left: 18px;
  display: flex;
  flex-direction: column;
  gap: 4px;
  font-size: 12.5px;
  line-height: 1.5;
  color: var(--dim);
}
</style>
