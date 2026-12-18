(() => {
  "use strict";

  const $ = (id) => document.getElementById(id);
  const MODE_LABEL = { heat: "制热", cool: "制冷", dry: "除湿", fan: "送风", auto: "自动" };
  const SPEED_LABEL = { auto: "自动", silent: "静音", low: "低风", medium: "中风", high: "高风" };
  const DAY_NAMES = ["周日", "周一", "周二", "周三", "周四", "周五", "周六"];

  const state = {
    meta: null,
    status: null,
    schedulesData: null,
    settings: null,
    activeTab: "schedules",
    tzOffsetSec: 8 * 3600,
    clockDeltaSec: 0,
    pendingTemp: null,
    tempTimer: null,
    theme: localStorage.getItem("xdu_ac_theme") || "auto",
  };

  function esc(s) {
    return String(s ?? "").replace(/[&<>"']/g, (c) => ({
      "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
    }[c]));
  }

  let toastTimer = null;
  function showToast(msg) {
    const el = $("toast");
    el.textContent = msg;
    el.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => { el.hidden = true; }, 2800);
  }

  async function api(method, path, body) {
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
      await init();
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

  // Theme handling
  function applyTheme() {
    const root = document.documentElement;
    if (state.theme === "auto") {
      root.removeAttribute("data-theme");
      $("btn-theme").textContent = "自动";
    } else if (state.theme === "dark") {
      root.setAttribute("data-theme", "dark");
      $("btn-theme").textContent = "深色";
    } else {
      root.setAttribute("data-theme", "light");
      $("btn-theme").textContent = "浅色";
    }
  }
  $("btn-theme").addEventListener("click", () => {
    const order = ["auto", "light", "dark"];
    state.theme = order[(order.indexOf(state.theme) + 1) % order.length];
    localStorage.setItem("xdu_ac_theme", state.theme);
    applyTheme();
  });
  applyTheme();

  // Router timezone-aware clock
  function syncClock(meta) {
    const nowLocal = Math.floor(Date.now() / 1000);
    state.clockDeltaSec = meta.server_unix - nowLocal;
    const m = /^(\d{4})-(\d{2})-(\d{2}) (\d{2}):(\d{2}):(\d{2})$/.exec(meta.server_time || "");
    if (m) {
      const asUTC = Date.UTC(+m[1], +m[2] - 1, +m[3], +m[4], +m[5], +m[6]) / 1000;
      state.tzOffsetSec = Math.round(asUTC - meta.server_unix);
    }
  }

  function routerNowUnix() {
    return Math.floor(Date.now() / 1000) + state.clockDeltaSec;
  }

  function formatRouterTS(unixSec, fmt) {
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

  function tickClock() {
    if (!state.meta) return;
    const nowU = routerNowUnix();
    $("hdr-clock").textContent = formatRouterTS(nowU, "hms");
    $("hdr-tz").textContent = state.meta.timezone || "Asia/Shanghai";
    if ($("info-time")) {
      $("info-time").textContent = formatRouterTS(nowU, "full");
    }
  }
  setInterval(tickClock, 1000);

  function formatRel(targetUnix) {
    const diff = targetUnix - routerNowUnix();
    if (diff <= 0) return "即将执行";
    const mins = Math.round(diff / 60);
    if (mins < 60) return `${mins} 分钟后`;
    const hrs = Math.floor(mins / 60);
    const rem = mins % 60;
    if (hrs < 24) return rem > 0 ? `${hrs} 小时 ${rem} 分钟后` : `${hrs} 小时后`;
    const days = Math.floor(hrs / 24);
    return `${days} 天 ${hrs % 24} 小时后`;
  }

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
  }
  document.querySelectorAll(".tab-btn").forEach((b) => {
    b.addEventListener("click", () => switchTab(b.dataset.tab));
  });
  $("btn-go-settings").addEventListener("click", () => switchTab("settings"));

  // Login / Logout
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

  // Render status strip & remote
  function renderStatus() {
    const st = state.status;
    if (!st) return;
    $("setup-callout").hidden = st.imei_configured;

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

    const snap = st.state;
    if (!snap) {
      powerBadge.textContent = st.imei_configured ? "待刷新" : "未绑定";
      powerBadge.className = "badge neutral";
      $("st-summary").textContent = st.imei_configured ? "点击右侧刷新获取空调状态" : "尚未绑定空调 IMEI";
      $("st-sub").textContent = "室温 -- · 上报时间 --";
      renderRemote(null);
      return;
    }

    if (snap.power) {
      powerBadge.textContent = "运行中";
      powerBadge.className = snap.mode === "heat" ? "badge heat" : "badge accent";
    } else {
      powerBadge.textContent = "已关机";
      powerBadge.className = "badge neutral";
    }

    const modeTxt = MODE_LABEL[snap.mode] || snap.mode;
    const extra = snap.heating ? " · 电辅热" : "";
    $("st-summary").textContent = snap.power
      ? `${modeTxt} ${snap.temperature}°C · ${SPEED_LABEL[snap.speed] || snap.speed}风${extra}`
      : `关机（上次设定 ${modeTxt} ${snap.temperature}°C）`;

    const indoor = snap.indoor_temperature != null ? `${snap.indoor_temperature}°C` : "--";
    const repTime = snap.device_timestamp ? formatRouterTS(snap.device_timestamp, "mdhm") : "--";
    const kwh = snap.energy_kwh != null ? ` · 累计 ${snap.energy_kwh.toFixed(1)} kWh` : "";
    $("st-sub").textContent = `室温 ${indoor} · 上报 ${repTime}${kwh}`;

    renderRemote(snap);
  }

  function renderRemote(snap) {
    if (!snap) {
      $("rm-indoor").textContent = "--";
      $("btn-power").textContent = "开机";
      $("btn-power").classList.remove("on");
      return;
    }
    $("rm-indoor").textContent = snap.indoor_temperature != null ? snap.indoor_temperature : "--";
    if (state.pendingTemp === null) {
      $("rm-temp").textContent = snap.temperature;
    }
    $("btn-power").textContent = snap.power ? "关机" : "开机";
    $("btn-power").classList.toggle("on", snap.power);

    document.querySelectorAll("#rm-modes .pill").forEach((b) => {
      b.classList.toggle("active", b.dataset.mode === snap.mode);
    });
    document.querySelectorAll("#rm-speeds .pill").forEach((b) => {
      b.classList.toggle("active", b.dataset.speed === snap.speed);
    });
    $("btn-swing").classList.toggle("active", !!snap.swing);
    $("btn-strong").classList.toggle("active", !!snap.strong);
    $("btn-heating").classList.toggle("active", !!snap.heating);
  }

  async function doRefresh(btn) {
    if (btn) btn.disabled = true;
    try {
      state.status = await api("POST", "/api/refresh", {});
      renderStatus();
      if (state.status.last_error) {
        showToast("刷新失败：" + state.status.last_error);
      } else {
        showToast("已更新空调状态");
      }
    } catch (err) {
      showToast(err.message);
    } finally {
      if (btn) btn.disabled = false;
    }
  }
  $("btn-refresh-home").addEventListener("click", () => doRefresh($("btn-refresh-home")));
  $("btn-refresh-remote").addEventListener("click", () => doRefresh($("btn-refresh-remote")));

  // Remote commands
  async function sendControl(action, desc) {
    const fb = $("rm-feedback");
    fb.textContent = `正在${desc}并回读确认…`;
    fb.className = "remote-feedback muted xs";
    try {
      state.status = await api("POST", "/api/control", action);
      renderStatus();
      fb.textContent = `已确认：${desc}`;
      fb.className = "remote-feedback xs";
    } catch (err) {
      fb.textContent = `操作失败：${err.message}`;
      fb.className = "remote-feedback err-text";
      showToast(err.message);
    }
  }

  $("btn-power").addEventListener("click", () => {
    const isOn = !!(state.status && state.status.state && state.status.state.power);
    sendControl({ power: !isOn }, !isOn ? "开机" : "关机");
  });

  function stepTemp(delta) {
    const cur = state.pendingTemp ?? (state.status && state.status.state ? state.status.state.temperature : 25);
    const next = Math.max(18, Math.min(32, cur + delta));
    state.pendingTemp = next;
    $("rm-temp").textContent = next;
    clearTimeout(state.tempTimer);
    state.tempTimer = setTimeout(async () => {
      const target = state.pendingTemp;
      state.pendingTemp = null;
      await sendControl({ temperature: target }, `调温至 ${target}°C`);
    }, 500);
  }
  $("btn-temp-down").addEventListener("click", () => stepTemp(-1));
  $("btn-temp-up").addEventListener("click", () => stepTemp(1));

  $("rm-modes").addEventListener("click", (e) => {
    const btn = e.target.closest("[data-mode]");
    if (!btn) return;
    sendControl({ mode: btn.dataset.mode }, `切换为${MODE_LABEL[btn.dataset.mode]}`);
  });
  $("rm-speeds").addEventListener("click", (e) => {
    const btn = e.target.closest("[data-speed]");
    if (!btn) return;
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

  // Schedules rendering
  function actionSummary(act) {
    if (!act) return [];
    if (act.power === false) return ["关机"];
    const tags = [];
    if (act.power === true) tags.push("开机");
    if (act.mode) tags.push(`${MODE_LABEL[act.mode] || act.mode}${act.temperature ? " " + act.temperature + "°C" : ""}`);
    else if (act.temperature) tags.push(`${act.temperature}°C`);
    if (act.speed) tags.push(`${SPEED_LABEL[act.speed] || act.speed}风`);
    if (act.heating) tags.push("电辅热");
    if (act.swing) tags.push("扫风");
    if (act.strong) tags.push("强力");
    return tags;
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

  function renderSchedules() {
    const data = state.schedulesData;
    if (!data) return;

    $("chk-pause-all").checked = !!data.pause_all;
    $("pause-banner").hidden = !data.pause_all;

    // Hero card
    const next = data.next;
    if (data.pause_all) {
      $("hero-title").textContent = "已放假暂停";
      $("hero-meta").textContent = "恢复开关后将继续按规则执行";
      $("hero-actions").hidden = true;
    } else if (!next) {
      $("hero-title").textContent = "暂无待执行的定时任务";
      $("hero-meta").textContent = "可点击下方「+ 新建定时」或快捷定时关机";
      $("hero-actions").hidden = true;
    } else {
      $("hero-title").textContent = next.retrying
        ? `${next.schedule_name} · 正在断电重试`
        : `${formatRouterTS(next.run_at, "mdhm")} · ${next.schedule_name}`;
      const actStr = actionSummary(next.action).join(" · ");
      const relStr = next.retrying ? "设备重连/恢复供电后自动生效" : formatRel(next.run_at);
      $("hero-meta").textContent = `${relStr} · ${actStr}${next.skipped ? "（本次已设跳过）" : ""}`;
      $("hero-actions").hidden = false;
      $("btn-hero-skip").textContent = next.skipped ? "取消跳过本次" : "跳过本次";
      $("btn-hero-skip").dataset.id = next.schedule_id;
    }

    const list = $("schedule-list");
    const items = data.schedules || [];
    if (items.length === 0) {
      list.innerHTML = `<div class="card muted" style="text-align:center;padding:24px;">还没有定时任务，点右上角「+ 新建定时」创建一个吧。</div>`;
      return;
    }

    list.innerHTML = items.map((sc) => {
      const clockText = sc.kind === "once" ? (sc.run_at || "").replace("T", " ") : sc.clock;
      const tags = actionSummary(sc.action).map((t) => `<span class="chip">${esc(t)}</span>`).join("");
      const winMin = Math.round((sc.retry_window_sec || data.default_retry_window_sec || 1200) / 60);

      let statusBadge = `<span class="badge muted-badge">待执行</span>`;
      if (!sc.enabled) {
        statusBadge = `<span class="badge muted-badge">已停用</span>`;
      } else if (sc.live && (sc.live.state === "running" || sc.live.state === "retrying")) {
        statusBadge = `<span class="badge warn">重试中 · 第 ${sc.live.attempts} 次${sc.live.last_error ? " (" + esc(sc.live.last_error) + ")" : ""}</span>`;
      } else if (sc.skipped_next) {
        const eff = sc.effective_next_at ? ` · 下次 ${formatRouterTS(sc.effective_next_at, "mdhm")}` : "";
        statusBadge = `<span class="badge accent">已跳过下次${esc(eff)}</span>`;
      } else if (sc.last_run) {
        const t = formatRouterTS(sc.last_run.finished_at, "mdhm");
        if (sc.last_run.status === "success") {
          statusBadge = `<span class="badge ok">上次成功 ${t}</span>`;
        } else if (sc.last_run.status === "skipped") {
          statusBadge = `<span class="badge muted-badge">上次已跳过 ${t}</span>`;
        } else {
          statusBadge = `<span class="badge err">上次失败 ${t}${sc.last_run.error ? " · " + esc(sc.last_run.error) : ""}</span>`;
        }
      }

      const skipBtnText = sc.skipped_next ? "取消跳过" : "跳过下次";
      const showSkip = sc.enabled && (sc.next_run_at || (sc.live && sc.live.active_slot));
      return `
        <article class="card sched-card ${sc.enabled ? "" : "disabled"}" data-id="${esc(sc.id)}">
          <div class="sched-top">
            <div>
              <div class="sched-time-block">
                <span class="sched-clock tabular">${esc(clockText)}</span>
                <span class="sched-name">${esc(sc.name)}</span>
                <span class="badge neutral">${esc(repeatLabel(sc))}</span>
              </div>
              <div class="sched-tags" style="margin-top:8px;">
                ${tags}
                <span class="chip muted">容错 ${winMin} 分</span>
              </div>
            </div>
            <label class="switch" title="启用/停用">
              <input class="js-toggle" type="checkbox" ${sc.enabled ? "checked" : ""}>
              <span class="slider"></span>
            </label>
          </div>
          <div class="sched-bottom">
            <div>${statusBadge}</div>
            <div class="sched-btns">
              ${showSkip ? `<button class="btn ghost sm js-skip" type="button">${skipBtnText}</button>` : ""}
              <button class="btn ghost sm js-edit" type="button">编辑</button>
              <button class="btn danger-ghost sm js-del" type="button">删除</button>
            </div>
          </div>
        </article>`;
    }).join("");
  }

  $("chk-pause-all").addEventListener("change", async (e) => {
    try {
      await api("POST", "/api/pause", { pause_all: e.target.checked });
      await loadSchedules();
      showToast(e.target.checked ? "已开启放假暂停" : "已恢复定时执行");
    } catch (err) {
      e.target.checked = !e.target.checked;
      showToast(err.message);
    }
  });

  $("btn-hero-skip").addEventListener("click", async () => {
    const id = $("btn-hero-skip").dataset.id;
    if (!id) return;
    try {
      await api("POST", `/api/schedules/${encodeURIComponent(id)}/skip`, {});
      await loadSchedules();
    } catch (err) {
      showToast(err.message);
    }
  });

  $("schedule-list").addEventListener("click", async (e) => {
    const card = e.target.closest(".sched-card");
    if (!card) return;
    const id = card.dataset.id;
    if (e.target.classList.contains("js-toggle")) {
      try {
        await api("POST", `/api/schedules/${encodeURIComponent(id)}/toggle`, { enabled: e.target.checked });
        await loadSchedules();
      } catch (err) {
        showToast(err.message);
        await loadSchedules();
      }
    } else if (e.target.classList.contains("js-skip")) {
      try {
        await api("POST", `/api/schedules/${encodeURIComponent(id)}/skip`, {});
        await loadSchedules();
      } catch (err) {
        showToast(err.message);
      }
    } else if (e.target.classList.contains("js-edit")) {
      const sc = (state.schedulesData.schedules || []).find((x) => x.id === id);
      if (sc) openScheduleModal(sc);
    } else if (e.target.classList.contains("js-del")) {
      if (!confirm("确定删除这条定时任务吗？")) return;
      try {
        await api("DELETE", `/api/schedules/${encodeURIComponent(id)}`);
        await loadSchedules();
        showToast("已删除定时任务");
      } catch (err) {
        showToast(err.message);
      }
    }
  });

  // Quick countdown off
  async function createCountdownOff(mins) {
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
      showToast(err.message);
    }
  }
  document.querySelectorAll(".quick-off-btn").forEach((b) => {
    b.addEventListener("click", () => createCountdownOff(parseInt(b.dataset.mins, 10)));
  });
  $("btn-custom-off").addEventListener("click", () => { $("countdown-modal").hidden = false; });
  $("btn-cd-cancel").addEventListener("click", () => { $("countdown-modal").hidden = true; });
  $("countdown-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    const mins = parseInt($("cd-minutes").value, 10);
    if (!mins || mins < 1) return;
    $("countdown-modal").hidden = true;
    await createCountdownOff(mins);
  });

  // Schedule Add/Edit Modal
  function syncModalFields() {
    const kind = $("f-kind").value;
    $("f-clock-wrap").hidden = kind === "once";
    $("f-weekdays-wrap").hidden = kind !== "weekly";
    $("f-runat-wrap").hidden = kind !== "once";
    const isOff = $("f-act-off").classList.contains("active");
    $("f-on-options").hidden = isOff;
  }

  function setWeekdayPills(days) {
    const set = new Set(days);
    document.querySelectorAll("#f-weekdays .day-pill").forEach((b) => {
      b.classList.toggle("active", set.has(parseInt(b.dataset.day, 10)));
    });
  }

  function openScheduleModal(sc) {
    $("modal-err").hidden = true;
    $("preset-row").hidden = !!sc;
    $("modal-title").textContent = sc ? "编辑定时任务" : "新建定时任务";
    $("f-id").value = sc ? sc.id : "";
    $("f-name").value = sc ? sc.name : "";
    $("f-kind").value = sc ? sc.kind : "weekly";
    $("f-clock").value = (sc && sc.clock) || "07:00";
    setWeekdayPills(sc && sc.weekdays ? sc.weekdays : [1, 2, 3, 4, 5]);
    $("f-runat").value = (sc && sc.run_at) || formatRouterTS(routerNowUnix() + 3600, "local");

    const act = (sc && sc.action) || { power: true, mode: "heat", temperature: 25, speed: "auto", heating: true };
    const isOff = act.power === false;
    $("f-act-on").classList.toggle("active", !isOff);
    $("f-act-off").classList.toggle("active", isOff);
    $("f-mode").value = act.mode || "heat";
    $("f-temp").value = act.temperature || 25;
    $("f-speed").value = act.speed || "auto";
    $("f-heating").checked = !!act.heating;
    $("f-swing").checked = !!act.swing;
    $("f-strong").checked = !!act.strong;
    $("f-window").value = sc && sc.retry_window_sec ? sc.retry_window_sec : "";
    $("f-interval").value = sc && sc.retry_interval_sec ? sc.retry_interval_sec : "";

    syncModalFields();
    $("sched-modal").hidden = false;
  }

  $("btn-add-schedule").addEventListener("click", () => openScheduleModal(null));
  $("btn-modal-close").addEventListener("click", () => { $("sched-modal").hidden = true; });
  $("btn-modal-cancel").addEventListener("click", () => { $("sched-modal").hidden = true; });
  $("f-kind").addEventListener("change", syncModalFields);
  $("f-act-on").addEventListener("click", () => {
    $("f-act-on").classList.add("active");
    $("f-act-off").classList.remove("active");
    syncModalFields();
  });
  $("f-act-off").addEventListener("click", () => {
    $("f-act-off").classList.add("active");
    $("f-act-on").classList.remove("active");
    syncModalFields();
  });
  $("f-weekdays").addEventListener("click", (e) => {
    const b = e.target.closest(".day-pill");
    if (b) b.classList.toggle("active");
  });
  document.querySelectorAll(".quick-days .link-btn").forEach((b) => {
    b.addEventListener("click", () => {
      setWeekdayPills(b.dataset.days.split(",").map((x) => parseInt(x, 10)));
    });
  });
  document.querySelectorAll(".preset-btn").forEach((b) => {
    b.addEventListener("click", () => {
      if (b.dataset.preset === "morning-heat") {
        $("f-name").value = "早起预热";
        $("f-kind").value = "weekly";
        $("f-clock").value = "07:00";
        setWeekdayPills([1, 2, 3, 4, 5]);
        $("f-act-on").click();
        $("f-mode").value = "heat";
        $("f-temp").value = 25;
        $("f-speed").value = "low";
        $("f-heating").checked = true;
        $("f-swing").checked = true;
        $("f-strong").checked = false;
      } else {
        $("f-name").value = "夜间自动关机";
        $("f-kind").value = "weekly";
        $("f-clock").value = "23:25";
        setWeekdayPills([0, 1, 2, 3, 4]);
        $("f-act-off").click();
      }
      syncModalFields();
    });
  });

  $("sched-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    const errEl = $("modal-err");
    errEl.hidden = true;
    const id = $("f-id").value;
    const kind = $("f-kind").value;
    const isOff = $("f-act-off").classList.contains("active");

    let action;
    if (isOff) {
      action = { power: false };
    } else {
      const strong = $("f-strong").checked;
      action = {
        power: true,
        mode: $("f-mode").value,
        temperature: parseInt($("f-temp").value, 10),
        speed: strong ? "auto" : $("f-speed").value,
        swing: $("f-swing").checked,
        strong,
        heating: $("f-heating").checked,
      };
    }

    const payload = {
      name: $("f-name").value.trim(),
      kind,
      clock: kind === "once" ? "" : $("f-clock").value,
      weekdays: kind === "weekly"
        ? Array.from(document.querySelectorAll("#f-weekdays .day-pill.active")).map((b) => parseInt(b.dataset.day, 10))
        : [],
      run_at: kind === "once" ? $("f-runat").value : "",
      action,
      retry_window_sec: $("f-window").value ? parseInt($("f-window").value, 10) : 0,
      retry_interval_sec: $("f-interval").value ? parseInt($("f-interval").value, 10) : 0,
    };

    try {
      if (id) {
        await api("PUT", `/api/schedules/${encodeURIComponent(id)}`, payload);
        showToast("已更新定时任务");
      } else {
        await api("POST", "/api/schedules", payload);
        showToast("已添加定时任务");
      }
      $("sched-modal").hidden = true;
      await loadSchedules();
    } catch (err) {
      errEl.textContent = err.message;
      errEl.hidden = false;
    }
  });

  // Settings & QR decode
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

  async function loadSettings() {
    try {
      const s = await api("GET", "/api/settings");
      state.settings = s;
      $("set-imei").value = s.imei || "";
      $("set-tz").value = s.timezone || "Asia/Shanghai";
      $("set-stale").value = s.stale_after_sec || 600;
      $("set-window").value = s.default_retry_window_sec || 1200;
      $("set-interval").value = s.default_retry_interval_sec || 30;
      $("pw-status").textContent = s.has_password
        ? "当前状态：已启用管理密码保护"
        : "当前状态：未设密码（局域网免密直连）";
      $("btn-clear-pw").hidden = !s.has_password;
    } catch (err) {
      showToast(err.message);
    }
  }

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
      await initMetaOnly();
      await loadStatus();
      await loadSchedules();
      showToast("设置已保存");
    } catch (err) {
      showToast(err.message);
    }
  });

  $("btn-test-imei").addEventListener("click", async () => {
    const box = $("test-result");
    box.hidden = false;
    box.textContent = "正在连接平台测试读取…";
    try {
      const res = await api("POST", "/api/settings/test", { imei: $("set-imei").value.trim() });
      const st = res.state;
      $("set-imei").value = res.imei;
      const indoor = st.indoor_temperature != null ? `${st.indoor_temperature}°C` : "--";
      box.textContent = `连接成功 (${res.imei})：当前${st.power ? "开机" : "关机"} · ${MODE_LABEL[st.mode] || st.mode} ${st.temperature}°C · 室温 ${indoor}`;
    } catch (err) {
      box.innerHTML = `<span class="err-text">测试失败：${esc(err.message)}</span>`;
    }
  });

  $("btn-save-pw").addEventListener("click", async () => {
    const pw = $("set-password").value;
    if (!pw || pw.length < 4) {
      showToast("密码长度至少需要 4 位");
      return;
    }
    try {
      await api("PUT", "/api/settings", { password: pw });
      $("set-password").value = "";
      await loadSettings();
      await initMetaOnly();
      showToast("密码已更新");
    } catch (err) {
      showToast(err.message);
    }
  });

  $("btn-clear-pw").addEventListener("click", async () => {
    if (!confirm("确定关闭访问密码保护吗？")) return;
    try {
      await api("PUT", "/api/settings", { clear_password: true });
      await loadSettings();
      await initMetaOnly();
      showToast("已恢复免密直连");
    } catch (err) {
      showToast(err.message);
    }
  });

  // QR Image Upload (Browser BarcodeDetector + Server PR #209 Template Reader)
  function isMobileCaptureDevice() {
    return /Android|iPhone|iPad|iPod|Mobile/i.test(navigator.userAgent) ||
      (window.matchMedia && window.matchMedia("(pointer: coarse)").matches);
  }

  function setupQRUI(meta) {
    const hasBrowserBD = "BarcodeDetector" in window;
    $("qr-upload-row").hidden = !(meta.qr_decode || hasBrowserBD);
    const mobile = isMobileCaptureDevice();
    $("btn-qr-camera").hidden = !mobile;
    $("btn-qr-upload").textContent = mobile ? "相册选图" : "选图识别二维码";
    if (!meta.qr_decode && hasBrowserBD) {
      $("qr-hint").textContent = "使用浏览器本地二维码识别";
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
    const origLabel = triggerBtn.textContent;
    camBtn.disabled = true;
    fileBtn.disabled = true;
    triggerBtn.textContent = "识别中…";
    try {
      let result = null;
      try {
        result = await normalizeImageBlob(file);
      } catch (_) {
        result = { blob: file };
      }
      if (result.imei) {
        $("set-imei").value = result.imei;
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
      showToast("识别成功：" + res.imei);
    } catch (err) {
      showToast(err.message);
    } finally {
      camBtn.disabled = false;
      fileBtn.disabled = false;
      triggerBtn.textContent = origLabel;
    }
  }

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

  async function initMetaOnly() {
    const meta = await api("GET", "/api/meta");
    state.meta = meta;
    syncClock(meta);
    tickClock();
    $("ntp-banner").hidden = !!meta.ntp_synced;
    $("btn-logout").hidden = !meta.auth_required || !meta.authenticated;
    $("info-version").textContent = `${meta.version} (${meta.edition === "lite" ? "OpenWrt 精简版" : "完整版"})`;
    $("about-commit").textContent = meta.commit && meta.commit !== "none" ? meta.commit : "--";
    $("info-qr").textContent = meta.qr_decode ? "服务端 + 浏览器支持" : ("BarcodeDetector" in window ? "仅浏览器支持" : "未内置（可直接粘贴链接）");
    setupQRUI(meta);
    return meta;
  }

  async function loadStatus() {
    state.status = await api("GET", "/api/status");
    renderStatus();
  }

  async function loadSchedules() {
    state.schedulesData = await api("GET", "/api/schedules");
    renderSchedules();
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
      showToast(err.message);
    }
  }

  // Light periodic UI sync (local memory only; zero upstream calls!)
  setInterval(() => {
    if (state.meta && (!state.meta.auth_required || state.meta.authenticated) && !document.hidden) {
      loadSchedules().catch(() => {});
    }
  }, 15000);

  init();
})();
