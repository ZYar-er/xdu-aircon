import {
  $, state, api, esc, MODE_LABEL, SPEED_LABEL, DAY_NAMES,
  iconHref, showToast, askConfirm,
} from "./core.js";
import { routerNowUnix, formatRouterTS, formatSmartDayTime, formatRel } from "./clock.js";

function actionTags(act) {
  if (!act) return [];
  if (act.power === false) return [{ text: "仅关机", cls: "danger" }];
  const tags = [];
  if (act.mode) {
    const cls = act.mode === "heat" ? "heat" : (act.mode === "cool" ? "cool" : "");
    const t = `${MODE_LABEL[act.mode] || act.mode}${act.temperature && act.mode !== "fan" ? " " + act.temperature + "°C" : ""}`;
    tags.push({ text: t, cls });
  } else if (act.temperature) {
    tags.push({ text: `${act.temperature}°C`, cls: "" });
  } else if (act.power === true) {
    tags.push({ text: "开机", cls: "" });
  }
  if (act.speed) tags.push({ text: `${SPEED_LABEL[act.speed] || act.speed}风`, cls: "" });
  if (act.heating) tags.push({ text: "电辅热", cls: "" });
  if (act.swing) tags.push({ text: "扫风", cls: "" });
  if (act.strong) tags.push({ text: "强力", cls: "" });
  return tags;
}

function actionSummaryText(act) {
  if (!act) return "";
  if (act.power === false) return "关机";
  const parts = ["开机"];
  if (act.mode) parts.push(`${MODE_LABEL[act.mode] || act.mode}${act.temperature && act.mode !== "fan" ? " " + act.temperature + "°C" : ""}`);
  if (act.speed) parts.push(`${SPEED_LABEL[act.speed] || act.speed}风`);
  if (act.heating) parts.push("电辅热");
  if (act.swing) parts.push("扫风");
  if (act.strong) parts.push("强力");
  return parts.join(" · ");
}

function repeatLabel(sc) {
  if (sc.kind === "daily") return "每天";
  if (sc.kind === "once") return "单次";
  const ds = (sc.weekdays || []).slice().sort((a, b) => a - b);
  if (ds.join(",") === "1,2,3,4,5") return "工作日";
  if (ds.join(",") === "0,6") return "周末";
  if (ds.join(",") === "0,1,2,3,4") return "周日至周四";
  return ds.map((d) => DAY_NAMES[d]).join(" ");
}

export function renderSchedules() {
  const data = state.schedulesData;
  if (!data) return;

  const pauseBtn = $("btn-pause-all");
  pauseBtn.classList.toggle("active", !!data.pause_all);
  pauseBtn.setAttribute("aria-pressed", data.pause_all ? "true" : "false");
  $("pause-banner").hidden = !data.pause_all;

  const next = data.next;
  if (data.pause_all) {
    $("hero-eyebrow").textContent = "定时调度已挂起";
    $("hero-title").textContent = "当前处于放假暂停状态";
    $("hero-meta").textContent = "点击下方「放假暂停」即可恢复自动执行";
    $("hero-actions").hidden = true;
  } else if (!next) {
    $("hero-eyebrow").textContent = "下一次定时";
    $("hero-title").textContent = "暂无待执行的定时任务";
    $("hero-meta").textContent = "点击下方「新建」或「延时关机」快速创建";
    $("hero-actions").hidden = true;
  } else {
    const relStr = next.retrying ? "正在断电重试" : formatRel(next.run_at);
    $("hero-eyebrow").textContent = `下一次定时 · ${relStr}`;
    $("hero-title").textContent = next.retrying
      ? `${next.schedule_name} · 等待恢复供电`
      : `${formatSmartDayTime(next.run_at)} · ${next.schedule_name}`;
    const actStr = actionSummaryText(next.action);
    $("hero-meta").textContent = `${actStr}${next.skipped ? "（本次已跳过）" : ""}`;
    $("hero-actions").hidden = false;
    $("btn-hero-skip").textContent = next.skipped ? "取消跳过" : "跳过本次";
    $("btn-hero-skip").dataset.id = next.schedule_id;
  }

  const list = $("schedule-list");
  const items = data.schedules || [];
  $("sched-count").textContent = String(items.length);

  if (items.length === 0) {
    list.innerHTML = `
      <div class="card empty-state">
        <div class="icon-badge accent-soft"><svg class="ic"><use href="${iconHref("ic-clock")}"/></svg></div>
        <strong>还没有定时任务</strong>
        <p class="muted xs">点击右上角「+ 新建」，为宿舍设置冬季早起预热或夜间自动关机。</p>
      </div>`;
    return;
  }

  list.innerHTML = items.map((sc) => {
    const isOnce = sc.kind === "once";
    const clockText = isOnce ? (sc.run_at || "").replace("T", " ").slice(5) : sc.clock;
    const winMin = Math.round((sc.retry_window_sec || data.default_retry_window_sec || 600) / 60);
    const isHeat = sc.action && sc.action.power !== false && sc.action.mode === "heat";
    const tagsHtml = actionTags(sc.action)
      .map((t) => `<span class="chip ${t.cls}">${esc(t.text)}</span>`)
      .join("");

    let stCls = "";
    let stText = "待执行";
    if (!sc.enabled) {
      stText = "已停用";
    } else if (sc.live && (sc.live.state === "running" || sc.live.state === "retrying")) {
      stCls = "warn";
      stText = `重试中 · 第 ${sc.live.attempts} 次${sc.live.last_error ? " (" + sc.live.last_error + ")" : ""}`;
    } else if (sc.skipped_next) {
      stCls = "accent";
      const eff = sc.effective_next_at ? ` · 下次 ${formatRouterTS(sc.effective_next_at, "mdhm")}` : "";
      stText = `已跳过本次${eff}`;
    } else if (sc.last_run) {
      const t = formatRouterTS(sc.last_run.finished_at, "mdhm");
      if (sc.last_run.status === "success") {
        stCls = "ok";
        stText = `上次成功 ${t}`;
      } else if (sc.last_run.status === "skipped") {
        stText = `上次已跳过 ${t}`;
      } else {
        stCls = "err";
        stText = `上次失败 ${t}${sc.last_run.error ? " · " + sc.last_run.error : ""}`;
      }
    } else if (sc.next_run_at) {
      stText = `将于 ${formatSmartDayTime(sc.next_run_at)} 执行`;
    }

    const skipBtnText = sc.skipped_next ? "取消跳过" : "跳过";
    const showSkip = sc.enabled && (sc.next_run_at || (sc.live && sc.live.active_slot));
    return `
      <article class="card sched-card ${sc.enabled ? "" : "disabled"}" data-id="${esc(sc.id)}">
        <div class="sched-top">
          <div class="sched-time-group">
            <span class="sched-clock tabular ${isOnce ? "once-clock" : ""}">${esc(clockText)}</span>
            <div class="sched-meta">
              <span class="sched-name">${esc(sc.name)}</span>
              <span class="muted xs">${esc(repeatLabel(sc))} · 容错 ${winMin} 分</span>
            </div>
          </div>
          <label class="switch ${isHeat ? "heat-switch" : ""}" title="启用或停用">
            <input class="js-toggle" type="checkbox" ${sc.enabled ? "checked" : ""}>
            <span class="slider"></span>
          </label>
        </div>
        <div class="sched-tags">${tagsHtml}</div>
        <div class="sched-bottom">
          <div class="run-status ${stCls}"><span class="status-dot"></span><span>${esc(stText)}</span></div>
          <div class="sched-btns">
            ${showSkip ? `<button class="btn ghost sm js-skip" type="button">${skipBtnText}</button>` : ""}
            <button class="btn ghost sm js-edit" type="button">编辑</button>
            <button class="icon-del-btn js-del" type="button" title="删除任务" aria-label="删除任务">
              <svg class="ic ic-xs"><use href="${iconHref("ic-trash")}"/></svg>
            </button>
          </div>
        </div>
      </article>`;
  }).join("");
}

export async function loadSchedules() {
  state.schedulesData = await api("GET", "/api/schedules");
  renderSchedules();
}

export async function createCountdownOff(mins) {
  const targetUnix = routerNowUnix() + mins * 60;
  const runAt = formatRouterTS(targetUnix, "local");
  const label = mins >= 60 && mins % 60 === 0 ? `${mins / 60}小时后关机` : `${mins}分钟后关机`;
  try {
    await api("POST", "/api/schedules", {
      name: label,
      enabled: true,
      kind: "once",
      run_at: runAt,
      action: { power: false },
    });
    await loadSchedules();
    showToast(`已设 ${formatRouterTS(targetUnix, "hm")} 自动关机`);
  } catch (err) {
    showToast(err.message, true);
  }
}

export function initSchedules({ onEditSchedule }) {
  $("btn-pause-all").addEventListener("click", async () => {
    const nextVal = !(state.schedulesData && state.schedulesData.pause_all);
    try {
      await api("POST", "/api/pause", { pause_all: nextVal });
      await loadSchedules();
      showToast(nextVal ? "已开启放假暂停" : "已恢复定时执行");
    } catch (err) {
      showToast(err.message, true);
    }
  });

  $("btn-hero-skip").addEventListener("click", async () => {
    const id = $("btn-hero-skip").dataset.id;
    if (!id) return;
    try {
      await api("POST", `/api/schedules/${encodeURIComponent(id)}/skip`, {});
      await loadSchedules();
      showToast("已更新跳过状态");
    } catch (err) {
      showToast(err.message, true);
    }
  });

  $("schedule-list").addEventListener("click", async (e) => {
    const card = e.target.closest(".sched-card");
    if (!card) return;
    const id = card.dataset.id;
    const sc = (state.schedulesData && state.schedulesData.schedules || []).find((x) => x.id === id);

    if (e.target.classList.contains("js-toggle")) {
      try {
        await api("POST", `/api/schedules/${encodeURIComponent(id)}/toggle`, { enabled: e.target.checked });
        await loadSchedules();
      } catch (err) {
        showToast(err.message, true);
        await loadSchedules();
      }
      return;
    }
    if (e.target.closest(".js-skip")) {
      try {
        await api("POST", `/api/schedules/${encodeURIComponent(id)}/skip`, {});
        await loadSchedules();
      } catch (err) {
        showToast(err.message, true);
      }
      return;
    }
    if (e.target.closest(".js-edit")) {
      if (sc) onEditSchedule(sc);
      return;
    }
    if (e.target.closest(".js-del")) {
      const ok = await askConfirm({
        title: `删除定时「${sc ? sc.name : "该任务"}」？`,
        desc: "删除后该规则将立即停止执行，此操作不可撤销。",
        okText: "确认删除",
        icon: "ic-trash",
      });
      if (!ok) return;
      try {
        await api("DELETE", `/api/schedules/${encodeURIComponent(id)}`);
        await loadSchedules();
        showToast("已删除定时任务");
      } catch (err) {
        showToast(err.message, true);
      }
    }
  });

  document.querySelectorAll(".quick-off-btn").forEach((b) => {
    b.addEventListener("click", () => createCountdownOff(parseInt(b.dataset.mins, 10)));
  });
}
