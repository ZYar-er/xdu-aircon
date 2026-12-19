import {
  $, state, api, MODE_LABEL, MODE_ICON, SPEED_LABEL,
  iconHref, setUseIcon, showToast,
} from "./core.js";

let gaugeTotalLen = 0;

export function updateGauge(temp) {
  const arc = $("gauge-arc");
  const thumb = $("gauge-thumb");
  if (!arc || !thumb) return;
  const clamped = Math.max(18, Math.min(32, Number(temp) || 25));
  const ratio = (clamped - 18) / (32 - 18);
  if (!gaugeTotalLen) {
    try { gaugeTotalLen = arc.getTotalLength(); } catch (_) { gaugeTotalLen = 342; }
  }
  if (!gaugeTotalLen) return;
  arc.style.strokeDasharray = `${gaugeTotalLen}`;
  arc.style.strokeDashoffset = `${gaugeTotalLen * (1 - ratio)}`;
  try {
    const pt = arc.getPointAtLength(gaugeTotalLen * ratio);
    thumb.setAttribute("cx", pt.x.toFixed(1));
    thumb.setAttribute("cy", pt.y.toFixed(1));
  } catch (_) {}
}

export function renderRemote(snap) {
  const pwrBtn = $("btn-power");
  const pwrTxt = $("btn-power-text");
  const pillIc = $("rm-mode-pill-ic");
  const pillTxt = $("rm-mode-pill-txt");

  if (!snap) {
    $("rm-indoor").textContent = "--";
    pwrTxt.textContent = "开启空调";
    pwrBtn.classList.remove("is-on");
    setUseIcon(pillIc, iconHref("ic-power"));
    pillTxt.textContent = "待同步";
    $("rm-temp-caption").textContent = "目标温度";
    updateGauge(state.pendingTemp ?? 25);
    return;
  }

  $("rm-indoor").textContent = snap.indoor_temperature != null ? snap.indoor_temperature : "--";
  const displayTemp = state.pendingTemp !== null ? state.pendingTemp : snap.temperature;
  $("rm-temp").textContent = displayTemp;
  updateGauge(displayTemp);

  pwrTxt.textContent = snap.power ? "关闭空调" : "开启空调";
  pwrBtn.classList.toggle("is-on", !!snap.power);

  const modeTxt = MODE_LABEL[snap.mode] || snap.mode;
  if (snap.power) {
    setUseIcon(pillIc, MODE_ICON[snap.mode] || iconHref("ic-sparkles"));
    pillTxt.textContent = `${modeTxt}运行中`;
  } else {
    setUseIcon(pillIc, iconHref("ic-power"));
    pillTxt.textContent = `已关机 · ${modeTxt}`;
  }

  const isFan = snap.mode === "fan";
  $("btn-temp-down").disabled = state.controlBusy || isFan || displayTemp <= 18;
  $("btn-temp-up").disabled = state.controlBusy || isFan || displayTemp >= 32;
  $("rm-temp-caption").textContent = isFan ? "送风模式不可调温" : "目标温度";

  document.querySelectorAll("#rm-modes .mode-tile").forEach((b) => {
    b.classList.toggle("active", b.dataset.mode === snap.mode);
  });
  const speedTrack = $("rm-speeds");
  const isStrong = !!snap.strong;
  speedTrack.classList.toggle("is-locked", isStrong);
  $("rm-speed-hint").textContent = isStrong ? "强力模式已锁定自动风" : "强力模式会锁定自动风";
  document.querySelectorAll("#rm-speeds .seg-btn").forEach((b) => {
    const effectiveSpeed = isStrong ? "auto" : snap.speed;
    b.classList.toggle("active", b.dataset.speed === effectiveSpeed);
  });
  $("btn-swing").classList.toggle("active", !!snap.swing);
  $("btn-strong").classList.toggle("active", isStrong);
  $("btn-heating").classList.toggle("active", !!snap.heating);
}

function setRemoteBusy(busy) {
  state.controlBusy = busy;
  $("btn-power").disabled = busy;
  document.querySelectorAll("#rm-modes .mode-tile, #rm-speeds .seg-btn, .extra-tile").forEach((b) => {
    b.disabled = busy;
  });
  if (state.status && state.status.state) {
    renderRemote(state.status.state);
  }
}

export function initRemote({ onStatusUpdated }) {
  async function sendControl(action, desc) {
    const refBtn = $("btn-refresh-remote");
    if (refBtn) refBtn.classList.add("spinning");
    setRemoteBusy(true);
    try {
      state.status = await api("POST", "/api/control", action);
      onStatusUpdated();
      showToast(`已确认：${desc}`);
    } catch (err) {
      showToast(`操作失败：${err.message}`, true);
    } finally {
      if (refBtn) refBtn.classList.remove("spinning");
      setRemoteBusy(false);
    }
  }

  $("btn-power").addEventListener("click", () => {
    const isOn = !!(state.status && state.status.state && state.status.state.power);
    sendControl({ power: !isOn }, !isOn ? "开启空调" : "关闭空调");
  });

  function stepTemp(delta) {
    const snap = state.status && state.status.state;
    if (snap && snap.mode === "fan") return;
    const cur = state.pendingTemp ?? (snap ? snap.temperature : 25);
    const next = Math.max(18, Math.min(32, cur + delta));
    if (next === cur) return;
    state.pendingTemp = next;
    $("rm-temp").textContent = next;
    updateGauge(next);
    $("btn-temp-down").disabled = next <= 18;
    $("btn-temp-up").disabled = next >= 32;
    clearTimeout(state.tempTimer);
    state.tempTimer = setTimeout(async () => {
      const target = state.pendingTemp;
      state.pendingTemp = null;
      await sendControl({ temperature: target }, `调温至 ${target}°C`);
    }, 480);
  }
  $("btn-temp-down").addEventListener("click", () => stepTemp(-1));
  $("btn-temp-up").addEventListener("click", () => stepTemp(1));

  $("rm-modes").addEventListener("click", (e) => {
    const btn = e.target.closest("[data-mode]");
    if (!btn || btn.disabled) return;
    sendControl({ mode: btn.dataset.mode }, `切换为${MODE_LABEL[btn.dataset.mode]}`);
  });
  $("rm-speeds").addEventListener("click", (e) => {
    const btn = e.target.closest("[data-speed]");
    if (!btn || btn.disabled) return;
    sendControl({ speed: btn.dataset.speed }, `调整风速为${SPEED_LABEL[btn.dataset.speed]}`);
  });
  $("btn-swing").addEventListener("click", () => {
    const cur = !!(state.status && state.status.state && state.status.state.swing);
    sendControl({ swing: !cur }, !cur ? "开启上下扫风" : "关闭上下扫风");
  });
  $("btn-strong").addEventListener("click", () => {
    const cur = !!(state.status && state.status.state && state.status.state.strong);
    sendControl({ strong: !cur }, !cur ? "开启强力模式" : "关闭强力模式");
  });
  $("btn-heating").addEventListener("click", () => {
    const cur = !!(state.status && state.status.state && state.status.state.heating);
    sendControl({ heating: !cur }, !cur ? "开启电辅热" : "关闭电辅热");
  });
}
