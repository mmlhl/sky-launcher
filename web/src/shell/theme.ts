// @summary 控制台暗色主题 Naive UI Token 覆写（与国服 App.vue 保持一致）
import type { GlobalThemeOverrides } from "naive-ui";

export const consoleThemeOverrides: GlobalThemeOverrides = {
  common: {
    primaryColor: "#d8b47c",
    primaryColorHover: "#e6c88f",
    primaryColorPressed: "#c8a468",
    primaryColorSuppl: "#d8b47c",
    bodyColor: "#09090a",
    cardColor: "#161619",
    modalColor: "#161619",
    popoverColor: "#1b1b1f",
    borderColor: "rgba(255, 255, 255, 0.10)",
    dividerColor: "rgba(255, 255, 255, 0.08)",
    textColorBase: "#f4f2ef",
    textColor2: "#c9c6c0",
    textColor3: "#a5a29c",
    borderRadius: "12px",
    borderRadiusSmall: "10px",
    fontSize: "14px"
  },
  Button: { fontWeightStrong: "600" },
  Modal: { borderRadius: "16px", titleFontSize: "16px", titleFontWeight: "600" },
  Switch: { railColorActive: "#d8b47c" }
};
