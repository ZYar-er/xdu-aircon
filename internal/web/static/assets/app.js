import { $, state, api, showToast, initConfirmDialog, setUnauthorizedHandler } from "./js/core.js";
import { initTheme } from "./js/theme.js";
import { syncClock, tickClock, startClockTicker } from "./js/clock.js";
import { renderStatus, loadStatus, initStatus } from "./js/status.js";
import { updateGauge, initRemote } from "./js/remote.js";
import { loadSchedules, initSchedules } from "./js/schedules.js";
import { openScheduleModal, initModals } from "./js/modal.js";
import { loadSettings, setupQRUI, initSettings } from "./js/settings.js";

function switchTab(tab) {
  state.activeTab = tab;
  document.querySelectorAll(".tab-btn").forEach((b) => {
    b.classList.toggle("active", b.dataset.tab === tab);
  });
  document.querySelectorAll(".tab-panel").forEach((p) => {
    const active = p.id === `tab-${tab}`;
    p.classList.toggle("active", active);
    p.hidden = !active;
  });
  if (tab === "settings" && !state.settings) {
    loadSettings();
  }
  if (tab === "remote") {
    const curTemp = state.pendingTemp ?? (state.status && state.status.state ? state.status.state.temperature : 25);
    updateGauge(curTemp);
  }
}

async function initMetaOnly() {
  const meta = await api("GET", "/api/meta");
  state.meta = meta;
  syncClock(meta);
  tickClock();
  $("ntp-banner").hidden = !!meta.ntp_synced;
  $("btn-logout").hidden = !meta.auth_required || !meta.authenticated;
  $("info-version").textContent = `${meta.version} (${meta.edition === "lite" ? "OpenWrt 精简版" : "完整版"})`;
  $("about-commit").textContent = meta.commit && meta.commit !== "none" ? meta.commit : "--";
  $("info-qr").textContent = meta.qr_decode
    ? "服务端 + 浏览器支持"
    : ("BarcodeDetector" in window ? "仅浏览器支持" : "未内置（可直接粘贴链接）");
  setupQRUI(meta);
  return meta;
}

async function init() {
  try {
    const meta = await initMetaOnly();
    if (meta.auth_required && !meta.authenticated) {
      $("login-view").hidden = false;
      $("main-view").hidden = true;
      return;
    }
    $("login-view").hidden = true;
    $("main-view").hidden = false;
    await Promise.all([loadStatus(), loadSchedules()]);
    if (state.activeTab === "settings") {
      await loadSettings();
    }
  } catch (err) {
    showToast(err.message, true);
  }
}

// Bootstrap
setUnauthorizedHandler(init);
initTheme();
initConfirmDialog();
startClockTicker();
initStatus();
initRemote({ onStatusUpdated: renderStatus });
initSchedules({ onEditSchedule: openScheduleModal });
initModals();
initSettings({ onMetaChanged: initMetaOnly });

document.querySelectorAll(".tab-btn").forEach((b) => {
  b.addEventListener("click", () => switchTab(b.dataset.tab));
});
$("btn-go-settings").addEventListener("click", () => switchTab("settings"));
$("btn-goto-remote").addEventListener("click", () => switchTab("remote"));

$("login-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const errEl = $("login-error");
  errEl.hidden = true;
  try {
    await api("POST", "/api/login", { password: $("login-password").value });
    $("login-password").value = "";
    await init();
  } catch (err) {
    errEl.textContent = err.message;
    errEl.hidden = false;
  }
});

$("btn-logout").addEventListener("click", async () => {
  await api("POST", "/api/logout", {});
  await init();
});

// Light periodic UI sync (local memory only; zero upstream calls!)
setInterval(() => {
  if (state.meta && (!state.meta.auth_required || state.meta.authenticated) && !document.hidden) {
    loadSchedules().catch(() => {});
  }
}, 15000);

init();
