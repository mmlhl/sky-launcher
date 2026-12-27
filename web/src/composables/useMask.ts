// @summary 全局隐私打码开关与账号名/ID 脱敏辅助函数
import { ref } from "vue";

const maskEnabled = ref(false);

export function useMask() {
  function setMask(v: boolean) {
    maskEnabled.value = v;
  }

  function maskText(text: string): string {
    if (!maskEnabled.value || !text) return text;
    if (text.includes("@")) {
      const [name, domain] = text.split("@");
      const head = name.slice(0, 2);
      return `${head}***@${domain}`;
    }
    const chars = Array.from(text);
    if (chars.length <= 2) return `${chars[0]}*`;
    if (chars.length <= 4) return `${chars[0]}**${chars[chars.length - 1]}`;
    return `${chars.slice(0, 2).join("")}***${chars.slice(-1).join("")}`;
  }

  function maskId(id: string): string {
    if (!maskEnabled.value || !id) return id;
    if (id.length <= 4) return "****";
    return `${id.slice(0, 2)}****${id.slice(-2)}`;
  }

  return { maskEnabled, setMask, maskText, maskId };
}
