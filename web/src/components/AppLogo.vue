<!-- @summary Sky Launcher 品牌星翼矢量徽标组件（支持圆角底板与纯净图形两种形态） -->
<script setup lang="ts">
import { computed, useId } from "vue";

withDefaults(
  defineProps<{
    size?: number;
    variant?: "badge" | "mark";
  }>(),
  {
    size: 22,
    variant: "badge",
  }
);

const uid = useId();
const bgId = computed(() => `sky-bg-${uid}`);
const rimId = computed(() => `sky-rim-${uid}`);
const starId = computed(() => `sky-star-${uid}`);
const wingId = computed(() => `sky-wing-${uid}`);
</script>

<template>
  <svg
    class="app-logo"
    :width="size"
    :height="size"
    viewBox="0 0 512 512"
    fill="none"
    aria-hidden="true"
  >
    <defs>
      <linearGradient :id="bgId" x1="64" y1="36" x2="448" y2="476" gradientUnits="userSpaceOnUse">
        <stop offset="0%" stop-color="#20212b" />
        <stop offset="100%" stop-color="#0b0c10" />
      </linearGradient>
      <linearGradient :id="rimId" x1="64" y1="32" x2="448" y2="480" gradientUnits="userSpaceOnUse">
        <stop offset="0%" stop-color="#f2dab0" stop-opacity="0.48" />
        <stop offset="100%" stop-color="#a8844c" stop-opacity="0.28" />
      </linearGradient>
      <linearGradient :id="starId" x1="256" y1="88" x2="256" y2="296" gradientUnits="userSpaceOnUse">
        <stop offset="0%" stop-color="#fff4db" />
        <stop offset="55%" stop-color="#ecd09b" />
        <stop offset="100%" stop-color="#cfa45f" />
      </linearGradient>
      <linearGradient :id="wingId" x1="256" y1="224" x2="256" y2="412" gradientUnits="userSpaceOnUse">
        <stop offset="0%" stop-color="#ebd09a" />
        <stop offset="100%" stop-color="#b88d4b" />
      </linearGradient>
    </defs>

    <template v-if="variant === 'badge'">
      <rect x="24" y="24" width="464" height="464" rx="112" :fill="`url(#${bgId})`" />
      <rect x="30" y="30" width="452" height="452" rx="106" :stroke="`url(#${rimId})`" stroke-width="6" />
    </template>

    <g :transform="variant === 'mark' ? 'translate(-44 -36) scale(1.17)' : undefined">
      <path
        d="M256 92 C266 156 286 178 344 192 C286 206 266 228 256 292 C246 228 226 206 168 192 C226 178 246 156 256 92 Z"
        :fill="`url(#${starId})`"
      />
      <path
        d="M104 236 C136 248 184 282 232 346 L232 406 C174 358 124 304 104 236 Z"
        :fill="`url(#${wingId})`"
      />
      <path
        d="M408 236 C376 248 328 282 280 346 L280 406 C338 358 388 304 408 236 Z"
        :fill="`url(#${wingId})`"
      />
      <path d="M256 356 L276 386 L256 416 L236 386 Z" fill="#f3dcb0" />
    </g>
  </svg>
</template>

<style scoped>
.app-logo {
  display: inline-block;
  flex-shrink: 0;
  vertical-align: middle;
}
</style>
