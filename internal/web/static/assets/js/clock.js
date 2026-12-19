import { $, state } from "./core.js";

export function syncClock(meta) {
  const nowLocal = Math.floor(Date.now() / 1000);
  state.clockDeltaSec = meta.server_unix - nowLocal;
  const m = /^(\d{4})-(\d{2})-(\d{2}) (\d{2}):(\d{2}):(\d{2})$/.exec(meta.server_time || "");
  if (m) {
    const asUTC = Date.UTC(+m[1], +m[2] - 1, +m[3], +m[4], +m[5], +m[6]) / 1000;
    state.tzOffsetSec = Math.round(asUTC - meta.server_unix);
  }
}

export function routerNowUnix() {
  return Math.floor(Date.now() / 1000) + state.clockDeltaSec;
}

export function formatRouterTS(unixSec, fmt) {
  const d = new Date((unixSec + state.tzOffsetSec) * 1000);
  const p = (n) => String(n).padStart(2, "0");
  const Y = d.getUTCFullYear();
  const M = p(d.getUTCMonth() + 1);
  const D = p(d.getUTCDate());
  const h = p(d.getUTCHours());
  const m = p(d.getUTCMinutes());
  const s = p(d.getUTCSeconds());
  if (fmt === "hms") return `${h}:${m}:${s}`;
  if (fmt === "hm") return `${h}:${m}`;
  if (fmt === "mdhm") return `${M}-${D} ${h}:${m}`;
  if (fmt === "local") return `${Y}-${M}-${D}T${h}:${m}`;
  return `${Y}-${M}-${D} ${h}:${m}:${s}`;
}

export function formatSmartDayTime(targetUnix) {
  const nowDay = formatRouterTS(routerNowUnix(), "local").slice(0, 10);
  const tmrDay = formatRouterTS(routerNowUnix() + 86400, "local").slice(0, 10);
  const tgtDay = formatRouterTS(targetUnix, "local").slice(0, 10);
  const hm = formatRouterTS(targetUnix, "hm");
  if (tgtDay === nowDay) return `今天 ${hm}`;
  if (tgtDay === tmrDay) return `明天 ${hm}`;
  return formatRouterTS(targetUnix, "mdhm");
}

export function formatRel(targetUnix) {
  const diff = targetUnix - routerNowUnix();
  if (diff <= 0) return "即将执行";
  const mins = Math.round(diff / 60);
  if (mins < 60) return `${mins} 分钟后`;
  const hrs = Math.floor(mins / 60);
  const rem = mins % 60;
  if (hrs < 24) return rem > 0 ? `${hrs} 小时 ${rem} 分后` : `${hrs} 小时后`;
  const days = Math.floor(hrs / 24);
  return `${days} 天 ${hrs % 24} 小时后`;
}

export function tickClock() {
  if (!state.meta) return;
  const nowU = routerNowUnix();
  $("hdr-clock").textContent = formatRouterTS(nowU, "hms");
  $("hdr-tz").textContent = state.meta.timezone || "Asia/Shanghai";
  if ($("info-time")) {
    $("info-time").textContent = formatRouterTS(nowU, "full");
  }
}

export function startClockTicker() {
  setInterval(tickClock, 1000);
}
