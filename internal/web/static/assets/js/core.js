export const ICON_SPRITE = "/assets/icons.svg";
export const iconHref = (name) => `${ICON_SPRITE}#${name}`;

export const MODE_LABEL = { heat: "制热", cool: "制冷", dry: "除湿", fan: "送风", auto: "自动" };
export const MODE_ICON = {
  heat: iconHref("ic-flame"),
  cool: iconHref("ic-snowflake"),
  dry: iconHref("ic-droplet"),
  fan: iconHref("ic-wind"),
  auto: iconHref("ic-sparkles"),
};
export const SPEED_LABEL = { auto: "自动", silent: "静音", low: "低风", medium: "中风", high: "高风" };
export function formatSpeedLabel(speed) {
  const label = SPEED_LABEL[speed] || speed;
  return label && !label.endsWith("风") ? `${label}风` : label;
}
export const DAY_NAMES = ["周日", "周一", "周二", "周三", "周四", "周五", "周六"];

export const $ = (id) => document.getElementById(id);

export const state = {
  meta: null,
  status: null,
  schedulesData: null,
  settings: null,
  activeTab: "schedules",
  tzOffsetSec: 8 * 3600,
  clockDeltaSec: 0,
  pendingTemp: null,
  tempTimer: null,
  controlBusy: false,
  theme: localStorage.getItem("xdu_ac_theme") || "auto",
};

export function esc(s) {
  return String(s ?? "").replace(/[&<>"']/g, (c) => ({
    "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
  }[c]));
}

export function setUseIcon(el, href) {
  if (!el) return;
  el.setAttribute("href", href);
}

// Toast with status icon
let toastTimer = null;
export function showToast(msg, isErr = false) {
  const el = $("toast");
  $("toast-text").textContent = msg;
  setUseIcon($("toast-icon"), iconHref(isErr ? "ic-alert" : "ic-check"));
  el.classList.toggle("is-err", !!isErr);
  el.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { el.hidden = true; }, isErr ? 4000 : 2800);
}

// Custom Confirm Dialog (replaces native window.confirm)
let confirmResolver = null;
export function closeConfirm(result) {
  $("confirm-modal").hidden = true;
  if (confirmResolver) {
    const fn = confirmResolver;
    confirmResolver = null;
    fn(result);
  }
}

export function askConfirm({ title, desc, okText = "确认", icon = "ic-trash" }) {
  $("confirm-title").textContent = title;
  $("confirm-desc").textContent = desc || "";
  $("btn-confirm-ok").textContent = okText;
  setUseIcon($("confirm-icon"), iconHref(icon));
  $("confirm-modal").hidden = false;
  $("btn-confirm-cancel").focus();
  return new Promise((resolve) => {
    confirmResolver = resolve;
  });
}

export function initConfirmDialog() {
  $("btn-confirm-cancel").addEventListener("click", () => closeConfirm(false));
  $("btn-confirm-ok").addEventListener("click", () => closeConfirm(true));
  $("confirm-modal").addEventListener("click", (e) => {
    if (e.target === $("confirm-modal")) closeConfirm(false);
  });
}

// API client
let unauthorizedHandler = null;
export function setUnauthorizedHandler(fn) {
  unauthorizedHandler = fn;
}

export async function api(method, path, body) {
  const headers = {};
  if (method !== "GET" && method !== "HEAD") {
    headers["X-Requested-With"] = "1";
  }
  const opts = { method, headers, credentials: "same-origin" };
  if (body instanceof FormData) {
    opts.body = body;
  } else if (body !== undefined) {
    headers["Content-Type"] = "application/json";
    opts.body = JSON.stringify(body);
  }
  const resp = await fetch(path, opts);
  if (resp.status === 401) {
    if (unauthorizedHandler) await unauthorizedHandler();
    throw new Error("登录状态已过期，请重新输入密码");
  }
  if (resp.status === 204) return null;
  const text = await resp.text();
  let data = null;
  try { data = text ? JSON.parse(text) : null; } catch (_) {}
  if (!resp.ok) {
    throw new Error((data && data.error) || `请求失败 (${resp.status})`);
  }
  return data;
}
