// @summary 前端应用挂载入口（支持 ?dock=<id> 轻量停靠容器页与主控台双入口分流）
import { createApp } from "vue";
import "./styles/global.css";
import "./styles/console-shell.css";
import "./styles/settings-modal.css";
import App from "./App.vue";
import DockContainerApp from "./dock/DockContainerApp.vue";

const dockId = new URLSearchParams(window.location.search).get("dock");
createApp(dockId ? DockContainerApp : App).mount("#app");
