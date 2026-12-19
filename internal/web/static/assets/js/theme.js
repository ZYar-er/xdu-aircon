import { $, state, iconHref, setUseIcon, showToast } from "./core.js";

function updateMetaThemeColor() {
  const meta = document.querySelector('meta[name="theme-color"]');
  if (!meta) return;
  const isDark = state.theme === "dark" ||
    (state.theme === "auto" && window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches);
  meta.setAttribute("content", isDark ? "#0B0E14" : "#F2F4F8");
}

export function applyTheme() {
  const root = document.documentElement;
  const btn = $("btn-theme");
  const useEl = $("theme-icon").querySelector("use");
  if (state.theme === "auto") {
    root.removeAttribute("data-theme");
    setUseIcon(useEl, iconHref("ic-auto-theme"));
    btn.title = "切换主题：跟随系统";
    btn.setAttribute("aria-label", "当前主题：跟随系统，点击切换");
  } else if (state.theme === "dark") {
    root.setAttribute("data-theme", "dark");
    setUseIcon(useEl, iconHref("ic-moon"));
    btn.title = "切换主题：深色";
    btn.setAttribute("aria-label", "当前主题：深色，点击切换");
  } else {
    root.setAttribute("data-theme", "light");
    setUseIcon(useEl, iconHref("ic-sun"));
    btn.title = "切换主题：浅色";
    btn.setAttribute("aria-label", "当前主题：浅色，点击切换");
  }
  updateMetaThemeColor();
}

export function setClimateMood(snap) {
  if (!snap || !snap.power) {
    document.body.dataset.climate = "off";
    return;
  }
  const mode = snap.mode || "auto";
  document.body.dataset.climate = ["heat", "cool", "dry", "fan", "auto"].includes(mode) ? mode : "auto";
}

export function initTheme() {
  $("btn-theme").addEventListener("click", () => {
    const order = ["auto", "light", "dark"];
    state.theme = order[(order.indexOf(state.theme) + 1) % order.length];
    localStorage.setItem("xdu_ac_theme", state.theme);
    applyTheme();
    const labels = { auto: "主题：跟随系统", light: "主题：浅色模式", dark: "主题：深色模式" };
    showToast(labels[state.theme]);
  });
  if (window.matchMedia) {
    window.matchMedia("(prefers-color-scheme: dark)").addEventListener("change", updateMetaThemeColor);
  }
  applyTheme();
}
