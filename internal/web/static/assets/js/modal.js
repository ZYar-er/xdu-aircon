import { $, state, api, showToast, closeConfirm } from "./core.js";
import { routerNowUnix, formatRouterTS } from "./clock.js";
import { loadSchedules, createCountdownOff } from "./schedules.js";

function setModalKind(kind) {
  $("f-kind").value = kind;
  document.querySelectorAll("#f-kind-seg .seg-btn").forEach((b) => {
    b.classList.toggle("active", b.dataset.kind === kind);
  });
  $("f-clock-wrap").hidden = kind === "once";
  $("f-weekdays-wrap").hidden = kind !== "weekly";
  $("f-runat-wrap").hidden = kind !== "once";
}

function setModalMode(mode) {
  $("f-mode").value = mode;
  document.querySelectorAll("#f-mode-pills .mini-pill").forEach((b) => {
    b.classList.toggle("active", b.dataset.fmode === mode);
  });
  const isFan = mode === "fan";
  $("f-temp-down").disabled = isFan;
  $("f-temp-up").disabled = isFan;
  $("f-temp-display").style.opacity = isFan ? "0.4" : "1";
  $("f-temp-display").style.color = mode === "cool" ? "var(--cool)" : (mode === "heat" ? "var(--heat)" : "var(--accent)");
}

function setModalTemp(val) {
  const t = Math.max(18, Math.min(32, parseInt(val, 10) || 25));
  $("f-temp").value = String(t);
  $("f-temp-display").textContent = `${t}°C`;
}

function setModalSpeed(speed) {
  $("f-speed").value = speed;
  const locked = $("f-strong").checked;
  const effective = locked ? "auto" : speed;
  $("f-speed-pills").classList.toggle("is-locked", locked);
  document.querySelectorAll("#f-speed-pills .mini-sp").forEach((b) => {
    b.classList.toggle("active", b.dataset.fspeed === effective);
  });
}

function syncModalAction() {
  const isOff = $("f-act-off").classList.contains("active");
  $("f-on-options").hidden = isOff;
}

function setWeekdayPills(days) {
  const set = new Set(days);
  document.querySelectorAll("#f-weekdays .day-pill").forEach((b) => {
    b.classList.toggle("active", set.has(parseInt(b.dataset.day, 10)));
  });
}

export function openScheduleModal(sc) {
  $("modal-err").hidden = true;
  $("preset-row").hidden = !!sc;
  $("modal-title").textContent = sc ? "编辑定时任务" : "新建定时任务";
  $("btn-modal-save").textContent = sc ? "保存修改" : "保存定时任务";
  $("f-id").value = sc ? sc.id : "";
  $("f-name").value = sc ? sc.name : "";
  $("f-clock").value = (sc && sc.clock) || "07:00";
  setModalKind(sc ? sc.kind : "weekly");
  setWeekdayPills(sc && sc.weekdays ? sc.weekdays : [1, 2, 3, 4, 5]);
  $("f-runat").value = (sc && sc.run_at) || formatRouterTS(routerNowUnix() + 3600, "local");

  // Electric heating is NOT enabled by default
  const act = (sc && sc.action) || { power: true, mode: "heat", temperature: 25, speed: "auto", heating: false };
  const isOff = act.power === false;
  $("f-act-on").classList.toggle("active", !isOff);
  $("f-act-off").classList.toggle("active", isOff);
  $("f-heating").checked = !!act.heating;
  $("f-swing").checked = !!act.swing;
  $("f-strong").checked = !!act.strong;
  setModalMode(act.mode || "heat");
  setModalTemp(act.temperature || 25);
  setModalSpeed(act.speed || "auto");
  syncModalAction();

  const defWinMin = Math.round(((state.schedulesData && state.schedulesData.default_retry_window_sec) || 600) / 60);
  const defInt = (state.settings && state.settings.default_retry_interval_sec) || 30;
  $("adv-summary-text").textContent = `高级重试容错 · 默认 ${defWinMin} 分钟 / ${defInt} 秒`;
  $("f-window").value = sc && sc.retry_window_sec ? sc.retry_window_sec : "";
  $("f-interval").value = sc && sc.retry_interval_sec ? sc.retry_interval_sec : "";

  $("sched-modal").hidden = false;
}

export function initModals() {
  // Schedule modal triggers & controls
  $("btn-add-schedule").addEventListener("click", () => openScheduleModal(null));
  $("btn-modal-close").addEventListener("click", () => { $("sched-modal").hidden = true; });
  $("btn-modal-cancel").addEventListener("click", () => { $("sched-modal").hidden = true; });
  $("sched-modal").addEventListener("click", (e) => {
    if (e.target === $("sched-modal")) $("sched-modal").hidden = true;
  });

  $("f-kind-seg").addEventListener("click", (e) => {
    const b = e.target.closest("[data-kind]");
    if (b) setModalKind(b.dataset.kind);
  });
  $("f-act-on").addEventListener("click", () => {
    $("f-act-on").classList.add("active");
    $("f-act-off").classList.remove("active");
    syncModalAction();
  });
  $("f-act-off").addEventListener("click", () => {
    $("f-act-off").classList.add("active");
    $("f-act-on").classList.remove("active");
    syncModalAction();
  });
  $("f-mode-pills").addEventListener("click", (e) => {
    const b = e.target.closest("[data-fmode]");
    if (b) setModalMode(b.dataset.fmode);
  });
  $("f-temp-down").addEventListener("click", () => setModalTemp(parseInt($("f-temp").value, 10) - 1));
  $("f-temp-up").addEventListener("click", () => setModalTemp(parseInt($("f-temp").value, 10) + 1));
  $("f-speed-pills").addEventListener("click", (e) => {
    const b = e.target.closest("[data-fspeed]");
    if (!b) return;
    if ($("f-strong").checked) {
      $("f-strong").checked = false;
    }
    setModalSpeed(b.dataset.fspeed);
  });
  $("f-strong").addEventListener("change", () => setModalSpeed($("f-speed").value));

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
        setModalKind("weekly");
        $("f-clock").value = "07:00";
        setWeekdayPills([1, 2, 3, 4, 5]);
        $("f-act-on").click();
        $("f-strong").checked = false;
        $("f-heating").checked = false;
        $("f-swing").checked = true;
        setModalMode("heat");
        setModalTemp(25);
        setModalSpeed("low");
      } else {
        $("f-name").value = "夜间自动关机";
        setModalKind("weekly");
        $("f-clock").value = "23:25";
        setWeekdayPills([0, 1, 2, 3, 4]);
        $("f-act-off").click();
      }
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

  // Custom countdown modal
  $("btn-custom-off").addEventListener("click", () => {
    $("countdown-modal").hidden = false;
    $("cd-minutes").focus();
  });
  $("btn-cd-cancel").addEventListener("click", () => { $("countdown-modal").hidden = true; });
  $("btn-cd-close").addEventListener("click", () => { $("countdown-modal").hidden = true; });
  $("countdown-modal").addEventListener("click", (e) => {
    if (e.target === $("countdown-modal")) $("countdown-modal").hidden = true;
  });
  document.querySelectorAll(".cd-preset").forEach((b) => {
    b.addEventListener("click", () => { $("cd-minutes").value = b.dataset.mins; });
  });
  $("countdown-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    const mins = parseInt($("cd-minutes").value, 10);
    if (!mins || mins < 1) return;
    $("countdown-modal").hidden = true;
    await createCountdownOff(mins);
  });

  // Escape key closes topmost overlay
  document.addEventListener("keydown", (e) => {
    if (e.key !== "Escape") return;
    if (!$("confirm-modal").hidden) { closeConfirm(false); return; }
    if (!$("countdown-modal").hidden) { $("countdown-modal").hidden = true; return; }
    if (!$("sched-modal").hidden) { $("sched-modal").hidden = true; return; }
  });
}
