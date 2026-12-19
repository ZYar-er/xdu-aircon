import {
  $, state, api, esc, MODE_LABEL,
  iconHref, showToast, askConfirm,
} from "./core.js";
import { loadStatus } from "./status.js";
import { loadSchedules } from "./schedules.js";

function markSettingsDirty(dirty) {
  $("settings-dirty-badge").hidden = !dirty;
}

function isMobileCaptureDevice() {
  return /Android|iPhone|iPad|iPod|Mobile/i.test(navigator.userAgent) ||
    (window.matchMedia && window.matchMedia("(pointer: coarse)").matches);
}

export function setupQRUI(meta) {
  const hasBrowserBD = "BarcodeDetector" in window;
  $("qr-upload-row").hidden = !(meta.qr_decode || hasBrowserBD);
  const mobile = isMobileCaptureDevice();
  $("btn-qr-camera").hidden = !mobile;
  $("btn-qr-upload-txt").textContent = mobile ? "相册选图" : "选图识别二维码";
}

export async function loadSettings() {
  try {
    const s = await api("GET", "/api/settings");
    state.settings = s;
    $("set-imei").value = s.imei || "";
    $("set-tz").value = s.timezone || "Asia/Shanghai";
    $("set-stale").value = s.stale_after_sec || 600;
    $("set-window").value = s.default_retry_window_sec || 600;
    $("set-interval").value = s.default_retry_interval_sec || 30;
    const pwBadge = $("pw-status-badge");
    pwBadge.textContent = s.has_password ? "密码已启用" : "局域网免密";
    pwBadge.className = s.has_password ? "badge ok" : "badge neutral";
    $("btn-clear-pw").hidden = !s.has_password;
    markSettingsDirty(false);
  } catch (err) {
    showToast(err.message, true);
  }
}

async function normalizeImageBlob(file) {
  const bmp = await createImageBitmap(file);
  try {
    const maxSide = 1800;
    const scale = Math.min(1, maxSide / Math.max(bmp.width, bmp.height));
    const w = Math.max(1, Math.round(bmp.width * scale));
    const h = Math.max(1, Math.round(bmp.height * scale));
    const canvas = document.createElement("canvas");
    canvas.width = w;
    canvas.height = h;
    const ctx = canvas.getContext("2d");
    ctx.fillStyle = "#fff";
    ctx.fillRect(0, 0, w, h);
    ctx.drawImage(bmp, 0, 0, w, h);

    if ("BarcodeDetector" in window) {
      try {
        const detector = new window.BarcodeDetector({ formats: ["qr_code"] });
        const codes = await detector.detect(canvas);
        for (const c of codes) {
          const m = (c.rawValue || "").match(/\d{15}/);
          if (m) return { imei: m[0] };
        }
      } catch (_) {}
    }

    const blob = await new Promise((resolve) => canvas.toBlob(resolve, "image/png"));
    return { blob };
  } finally {
    bmp.close();
  }
}

async function decodeQRFile(file, triggerBtn) {
  const camBtn = $("btn-qr-camera");
  const fileBtn = $("btn-qr-upload");
  const span = triggerBtn.querySelector("span");
  const origLabel = span ? span.textContent : triggerBtn.textContent;
  camBtn.disabled = true;
  fileBtn.disabled = true;
  if (span) span.textContent = "识别中…";
  try {
    let result = null;
    try {
      result = await normalizeImageBlob(file);
    } catch (_) {
      result = { blob: file };
    }
    if (result.imei) {
      $("set-imei").value = result.imei;
      markSettingsDirty(true);
      showToast("识别成功：" + result.imei);
      return;
    }
    if (!state.meta || !state.meta.qr_decode) {
      throw new Error("未能从图片中识别到二维码，请直接粘贴链接或输入 15 位 IMEI");
    }
    const fd = new FormData();
    fd.append("file", result.blob || file, "qr.png");
    const res = await api("POST", "/api/qr/decode", fd);
    $("set-imei").value = res.imei;
    markSettingsDirty(true);
    showToast("识别成功：" + res.imei);
  } catch (err) {
    showToast(err.message, true);
  } finally {
    camBtn.disabled = false;
    fileBtn.disabled = false;
    if (span) span.textContent = origLabel;
  }
}

export function initSettings({ onMetaChanged }) {
  ["set-imei", "set-tz", "set-stale", "set-window", "set-interval"].forEach((id) => {
    $(id).addEventListener("input", () => markSettingsDirty(true));
  });

  $("set-imei").addEventListener("input", () => {
    const val = $("set-imei").value;
    if (val.length > 15) {
      const m = val.match(/\d{15}/);
      if (m) {
        $("set-imei").value = m[0];
        showToast("已自动提取 15 位 IMEI");
      }
    }
  });

  $("btn-save-settings").addEventListener("click", async () => {
    try {
      const res = await api("PUT", "/api/settings", {
        imei: $("set-imei").value.trim(),
        timezone: $("set-tz").value.trim(),
        stale_after_sec: parseInt($("set-stale").value, 10),
        default_retry_window_sec: parseInt($("set-window").value, 10),
        default_retry_interval_sec: parseInt($("set-interval").value, 10),
      });
      state.settings = res;
      $("set-imei").value = res.imei || "";
      markSettingsDirty(false);
      await onMetaChanged();
      await loadStatus();
      await loadSchedules();
      showToast("设备与策略已保存");
    } catch (err) {
      showToast(err.message, true);
    }
  });

  $("btn-test-imei").addEventListener("click", async () => {
    const box = $("test-result");
    box.hidden = false;
    box.className = "test-box";
    box.textContent = "正在连接平台测试读取…";
    try {
      const res = await api("POST", "/api/settings/test", { imei: $("set-imei").value.trim() });
      const st = res.state;
      $("set-imei").value = res.imei;
      const indoor = st.indoor_temperature != null ? `${st.indoor_temperature}°C` : "--";
      box.className = "test-box ok";
      box.innerHTML = `<svg class="ic ic-xs"><use href="${iconHref("ic-check")}"/></svg><span>连接正常 (${esc(res.imei)}) · 当前${st.power ? "开机" : "关机"} · ${esc(MODE_LABEL[st.mode] || st.mode)} ${st.temperature}°C · 室温 ${esc(indoor)}</span>`;
    } catch (err) {
      box.className = "test-box err";
      box.innerHTML = `<svg class="ic ic-xs"><use href="${iconHref("ic-alert")}"/></svg><span>测试失败：${esc(err.message)}</span>`;
    }
  });

  $("btn-save-pw").addEventListener("click", async () => {
    const pw = $("set-password").value;
    if (!pw || pw.length < 4) {
      showToast("密码长度至少需要 4 位", true);
      return;
    }
    try {
      await api("PUT", "/api/settings", { password: pw });
      $("set-password").value = "";
      await loadSettings();
      await onMetaChanged();
      showToast("管理密码已更新");
    } catch (err) {
      showToast(err.message, true);
    }
  });

  $("btn-clear-pw").addEventListener("click", async () => {
    const ok = await askConfirm({
      title: "关闭访问密码保护？",
      desc: "关闭后，局域网内任意设备将无需密码即可访问控制面板。",
      okText: "确认关闭",
      icon: "ic-lock",
    });
    if (!ok) return;
    try {
      await api("PUT", "/api/settings", { clear_password: true });
      await loadSettings();
      await onMetaChanged();
      showToast("已恢复局域网免密直连");
    } catch (err) {
      showToast(err.message, true);
    }
  });

  $("btn-qr-camera").addEventListener("click", () => $("qr-camera-input").click());
  $("btn-qr-upload").addEventListener("click", () => $("qr-file-input").click());
  $("qr-camera-input").addEventListener("change", (e) => {
    const file = e.target.files && e.target.files[0];
    e.target.value = "";
    if (file) decodeQRFile(file, $("btn-qr-camera"));
  });
  $("qr-file-input").addEventListener("change", (e) => {
    const file = e.target.files && e.target.files[0];
    e.target.value = "";
    if (file) decodeQRFile(file, $("btn-qr-upload"));
  });
}
