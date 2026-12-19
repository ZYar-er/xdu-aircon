import {
  $, state, api, MODE_LABEL, MODE_ICON, SPEED_LABEL,
  iconHref, setUseIcon, showToast,
} from "./core.js";
import { setClimateMood } from "./theme.js";
import { formatRouterTS } from "./clock.js";
import { renderRemote } from "./remote.js";

export function renderStatus() {
  const st = state.status;
  if (!st) return;
  $("setup-callout").hidden = st.imei_configured;
  $("status-hero-card").hidden = !st.imei_configured;

  const powerBadge = $("st-power-badge");
  const freshBadge = $("st-fresh-badge");
  const errLine = $("st-error-line");

  if (st.last_error) {
    errLine.textContent = `最近读取失败：${st.last_error}`;
    errLine.hidden = false;
  } else {
    errLine.hidden = true;
  }

  const freshMap = { recent: ["在线", "ok"], stale: ["较旧", "warn"], unknown: ["未知", "muted-badge"] };
  const [fLabel, fCls] = freshMap[st.freshness] || freshMap.unknown;
  freshBadge.textContent = fLabel;
  freshBadge.className = `badge ${fCls}`;
  $("rm-fresh").textContent = fLabel;
  $("rm-fresh").className = `badge ${fCls}`;

  const imeiBadge = $("imei-status-badge");
  if (imeiBadge) {
    if (!st.imei_configured) {
      imeiBadge.textContent = "未绑定";
      imeiBadge.className = "badge neutral";
    } else if (st.last_error) {
      imeiBadge.textContent = "通信异常";
      imeiBadge.className = "badge err";
    } else if (st.state) {
      imeiBadge.textContent = "● 已连通";
      imeiBadge.className = "badge ok";
    } else {
      imeiBadge.textContent = "已配置";
      imeiBadge.className = "badge accent";
    }
  }

  const snap = st.state;
  setClimateMood(snap);

  if (!snap) {
    setUseIcon($("st-mode-icon"), iconHref("ic-power"));
    $("st-mode-label").textContent = st.imei_configured ? "等待读取" : "未绑定空调";
    $("st-temp-val").hidden = true;
    powerBadge.textContent = st.imei_configured ? "待刷新" : "未绑定";
    powerBadge.className = "badge neutral";
    $("st-sub").textContent = st.imei_configured ? "点击右侧刷新获取空调状态" : "请先在设置页绑定 15 位 IMEI";
    $("st-meta").textContent = "上报时间 --";
    renderRemote(null);
    return;
  }

  const modeTxt = MODE_LABEL[snap.mode] || snap.mode;
  const speedTxt = `${SPEED_LABEL[snap.speed] || snap.speed}风`;
  const indoor = snap.indoor_temperature != null ? `${snap.indoor_temperature}°C` : "--";
  const repTime = snap.device_timestamp ? formatRouterTS(snap.device_timestamp, "mdhm") : "--";
  const kwh = snap.energy_kwh != null ? ` · 累计 ${snap.energy_kwh.toFixed(1)} kWh` : "";

  if (snap.power) {
    setUseIcon($("st-mode-icon"), MODE_ICON[snap.mode] || iconHref("ic-sparkles"));
    $("st-mode-label").textContent = modeTxt;
    $("st-temp-val").textContent = `${snap.temperature}°C`;
    $("st-temp-val").hidden = snap.mode === "fan";
    powerBadge.textContent = "运行中";
    powerBadge.className = snap.mode === "heat" ? "badge heat" : (snap.mode === "cool" ? "badge cool" : "badge accent");
    const extras = [];
    if (snap.heating) extras.push("电辅热");
    if (snap.swing) extras.push("扫风");
    if (snap.strong) extras.push("强力");
    $("st-sub").textContent = `${speedTxt} · 室温 ${indoor}${extras.length ? " · " + extras.join(" · ") : ""}`;
  } else {
    setUseIcon($("st-mode-icon"), iconHref("ic-power"));
    $("st-mode-label").textContent = "空调已关机";
    $("st-temp-val").hidden = true;
    powerBadge.textContent = "待机";
    powerBadge.className = "badge neutral";
    $("st-sub").textContent = `室温 ${indoor} · 上次设定 ${modeTxt} ${snap.temperature}°C`;
  }
  $("st-meta").textContent = `上报 ${repTime}${kwh}`;

  renderRemote(snap);
}

export async function loadStatus() {
  state.status = await api("GET", "/api/status");
  renderStatus();
}

export async function doRefresh(btn) {
  if (btn) {
    btn.disabled = true;
    btn.classList.add("spinning");
  }
  try {
    state.status = await api("POST", "/api/refresh", {});
    renderStatus();
    if (state.status.last_error) {
      showToast("刷新失败：" + state.status.last_error, true);
    } else {
      showToast("已更新空调状态");
    }
  } catch (err) {
    showToast(err.message, true);
  } finally {
    if (btn) {
      btn.disabled = false;
      btn.classList.remove("spinning");
    }
  }
}

export function initStatus() {
  $("btn-refresh-home").addEventListener("click", () => doRefresh($("btn-refresh-home")));
  $("btn-refresh-remote").addEventListener("click", () => doRefresh($("btn-refresh-remote")));
}
