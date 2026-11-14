/* =============================================================================
   NYBanner 3.0 — логика панели управления
   ========================================================================== */
"use strict";

const $ = id => document.getElementById(id);
const esc = s => String(s == null ? "" : s)
  .replace(/&/g, "&amp;").replace(/</g, "&lt;")
  .replace(/>/g, "&gt;").replace(/"/g, "&quot;");

const state = {
  me: null,
  devices: [],
  currentDevice: null,
  queue: [],
  schedule: [],
  snippets: [],
  updates: [],
  firmware: [],
  accounts: [],
  editingSnippet: null,
  weekdays: new Set(),
};

/* --------------------------------------------------------------- утилиты --- */
function toast(text, isErr) {
  const t = $("toast");
  t.textContent = text;
  t.className = "toast show" + (isErr ? " err" : "");
  clearTimeout(t._tid);
  t._tid = setTimeout(() => { t.className = "toast"; }, 3200);
}

function showMsg(el, text, kind) {
  if (!el) return;
  el.textContent = text;
  el.className = "msg " + kind;
  if (kind === "ok") {
    clearTimeout(el._tid);
    el._tid = setTimeout(() => {
      if (el.textContent === text) el.className = "msg";
    }, 5000);
  }
}

async function api(path, opts = {}) {
  const res = await fetch(path, {
    credentials: "same-origin",
    headers: Object.assign({ "Content-Type": "application/json" }, opts.headers || {}),
    ...opts,
  });
  let data = null;
  const ct = res.headers.get("Content-Type") || "";
  if (ct.includes("json")) data = await res.json().catch(() => null);
  if (!res.ok) {
    const msg = (data && data.error) || ("Ошибка HTTP " + res.status);
    throw new Error(msg);
  }
  return data;
}

/* ------------------------------------------------------------------ вход --- */
$("btnLogin").onclick = async () => {
  const username = $("lgUser").value.trim();
  const password = $("lgPass").value;
  const pin = $("lgPin").value.trim();

  if (!username || !password) {
    showMsg($("loginMsg"), "Введите логин и пароль", "err");
    return;
  }

  const btn = $("btnLogin");
  btn.disabled = true;
  btn.textContent = "Проверка…";

  try {
    const res = await api("/api/login", {
      method: "POST",
      body: JSON.stringify({ username, password, pin }),
    });
    $("lgPass").value = "";
    state.me = res;
    await enterApp();
  } catch (e) {
    showMsg($("loginMsg"), e.message, "err");
  } finally {
    btn.disabled = false;
    btn.textContent = "Войти в систему";
  }
};

["lgUser", "lgPass", "lgPin"].forEach(id => {
  $(id).addEventListener("keydown", e => {
    if (e.key === "Enter") $("btnLogin").click();
  });
});

async function enterApp() {
  $("loginScreen").classList.add("hidden");
  $("app").classList.remove("hidden");

  const me = state.me || await api("/api/me");
  state.me = me;

  $("userName").textContent = me.username || "—";
  $("userRole").textContent = me.super ? "суперпользователь" : "оператор";
  $("userAvatar").textContent = (me.username || "?")[0].toUpperCase();

  document.querySelectorAll(".super-only").forEach(el => {
    el.classList.toggle("hidden", !me.super);
  });

  await refreshAll();
}

$("btnLogout").onclick = async () => {
  try { await api("/api/logout", { method: "POST", body: "{}" }); } catch {}
  location.reload();
};

/* -------------------------------------------------------------- навигация -- */
document.querySelectorAll(".nav-item").forEach(btn => {
  btn.onclick = () => switchView(btn.dataset.view);
});

const VIEW_TITLES = {
  control: "Управление",
  schedule: "Календарь",
  code: "Код",
  updates: "Обновления",
  firmware: "Прошивки",
  settings: "Настройки",
  accounts: "Аккаунты",
  system: "Система",
};

function switchView(name) {
  document.querySelectorAll(".nav-item").forEach(b => {
    b.classList.toggle("active", b.dataset.view === name);
  });
  document.querySelectorAll(".view").forEach(v => {
    v.classList.toggle("active", v.id === "view-" + name);
  });
  $("viewTitle").textContent = VIEW_TITLES[name] || "";
  $("sidebar").classList.remove("open");

  if (name === "schedule") { loadSchedule(); fillDeviceSelect("taskDevice"); }
  if (name === "code") loadSnippets();
  if (name === "updates") { loadUpdates(); fillDeviceSelect("otaDevice"); loadFirmware(); }
  if (name === "firmware") loadFirmware();
  if (name === "system") loadSystemInfo();
  if (name === "accounts") loadAccounts();
}

$("burger").onclick = () => $("sidebar").classList.toggle("open");

/* ------------------------------------------------------------------ ленты -- */
async function refreshAll() {
  await loadDevices();
  try {
    const acc = await api("/api/accounts").catch(() => null);
    if (acc) $("curVersion").textContent = "3.0";
  } catch {}
  setServer(true);
}

function setServer(ok) {
  const el = $("srvState");
  el.className = "badge " + (ok ? "badge-on" : "badge-off");
  el.innerHTML = "<i></i>" + (ok ? "сервер в сети" : "нет связи");
}

async function loadDevices() {
  try {
    const data = await api("/api/devices");
    state.devices = data.devices || [];
    renderDevices();
    setServer(true);

    if (!state.currentDevice && state.devices.length) {
      selectDevice(state.devices[0].id);
    } else if (state.currentDevice) {
      renderDevices();
    }
  } catch (e) {
    setServer(false);
  }
}

function renderDevices() {
  const box = $("deviceList");
  if (!state.devices.length) {
    box.innerHTML = '<div class="empty">Ленты не добавлены. Нажмите «Найти ленты».</div>';
    $("controlPanel").classList.add("hidden");
    return;
  }

  box.innerHTML = "";
  state.devices.forEach(d => {
    const st = d.status || {};
    const online = d.online;
    const info = online
      ? `${d.ip} · ${st.demo ? "демо" : "задание v" + (st.version || 0)}` +
        (st.rssi ? ` · ${st.rssi} dBm` : "") + (st.fw ? ` · fw ${st.fw}` : "")
      : `${d.ip} · ${d.error || "нет связи"}`;

    const el = document.createElement("div");
    el.className = "device" + (d.id === state.currentDevice ? " sel" : "") + (online ? "" : " off");
    el.innerHTML = `
      <div class="dev-ico">${online ? "📺" : "📴"}</div>
      <div class="dev-meta">
        <div class="dev-name">${esc(d.name || d.id)}</div>
        <div class="dev-info">${esc(info)}</div>
      </div>
      <div class="dev-acts"></div>`;

    const acts = el.querySelector(".dev-acts");
    const b = document.createElement("button");
    b.className = "btn btn-sm" + (d.id === state.currentDevice ? " btn-ghost" : " btn-primary");
    b.textContent = d.id === state.currentDevice ? "Выбрана" : "Выбрать";
    b.onclick = () => selectDevice(d.id);
    acts.appendChild(b);

    box.appendChild(el);
  });
}

function selectDevice(id) {
  state.currentDevice = id;
  const d = state.devices.find(x => x.id === id);
  $("controlPanel").classList.remove("hidden");
  renderDevices();

  if (d && d.status) {
    const st = d.status;
    if (typeof st.bright === "number") {
      $("brightRange").value = st.bright;
      $("brightVal").textContent = st.bright;
    }
  }
  if (d && d.last_job && d.last_job.items) {
    state.queue = d.last_job.items.map(it => ({ ...it }));
    renderQueue();
  }
  drawPreview();
}

function currentDevice() {
  return state.devices.find(d => d.id === state.currentDevice);
}

function fillDeviceSelect(id) {
  const sel = $(id);
  if (!sel) return;
  sel.innerHTML = "";
  if (!state.devices.length) {
    sel.innerHTML = '<option value="">Нет лент</option>';
    return;
  }
  state.devices.forEach(d => {
    const o = document.createElement("option");
    o.value = d.id;
    o.textContent = (d.name || d.id) + (d.online ? "" : " (нет связи)");
    sel.appendChild(o);
  });
  if (state.currentDevice) sel.value = state.currentDevice;
}

/* ------------------------------------------------------------ обнаружение -- */
$("btnDiscover").onclick = async () => {
  const btn = $("btnDiscover");
  btn.disabled = true;
  btn.textContent = "Поиск…";
  try {
    const res = await api("/api/discover", { method: "POST", body: "{}" });
    if (res.count === 0) {
      toast("Ленты не ответили. Добавьте по IP.", true);
    } else {
      toast("Найдено лент: " + res.count);
    }
    await loadDevices();
  } catch (e) {
    toast(e.message, true);
  } finally {
    btn.disabled = false;
    btn.textContent = "Найти ленты";
  }
};

$("btnAddDevice").onclick = async () => {
  const vals = await openModal({
    title: "Добавить ленту",
    desc: "Адрес виден на панелях при первом включении.",
    fields: [
      { name: "ip", label: "IP-адрес", placeholder: "192.168.1.50", required: true },
      { name: "name", label: "Название", placeholder: "Лента 8x96" },
      { name: "pin", label: "PIN ленты", placeholder: "0000", maxlength: 4 },
    ],
    okText: "Добавить",
  });
  if (!vals) return;
  try {
    await api("/api/devices", { method: "POST", body: JSON.stringify(vals) });
    toast("Лента добавлена");
    await loadDevices();
  } catch (e) {
    toast(e.message, true);
  }
};

/* ---------------------------------------------------------------- очередь -- */
function renderQueue() {
  const box = $("queueList");
  if (!state.queue.length) {
    box.innerHTML = '<div class="empty sm">Очередь пуста.</div>';
    return;
  }
  box.innerHTML = "";
  state.queue.forEach((it, i) => {
    const div = document.createElement("div");
    div.className = "qitem";
    div.innerHTML = `
      <div class="qnum">${i + 1}</div>
      <div class="qtext">${esc(it.text)}</div>
      <div class="qmeta">эфф.${it.effect} · ${it.speed_px_s} px/с</div>`;
    const del = document.createElement("button");
    del.className = "btn btn-sm";
    del.textContent = "✕";
    del.onclick = () => { state.queue.splice(i, 1); renderQueue(); drawPreview(); };
    div.appendChild(del);
    box.appendChild(div);
  });
}

function readForm() {
  const text = $("txtInput").value.trim();
  if (!text) throw new Error("Введите текст");
  return {
    text,
    effect: parseInt($("txtEffect").value, 10),
    speed_px_s: parseFloat($("txtSpeed").value),
    pause_ms: parseInt($("txtPause").value, 10),
  };
}

async function sendItems(items, msgEl) {
  if (!state.currentDevice) throw new Error("Не выбрана лента");
  await api(`/api/devices/${encodeURIComponent(state.currentDevice)}/job`, {
    method: "POST",
    body: JSON.stringify({ items }),
  });
  showMsg(msgEl, "Отправлено на ленту", "ok");
  await loadDevices();
}

$("btnQueueAdd").onclick = () => {
  try {
    state.queue.push(readForm());
    $("txtInput").value = "";
    renderQueue();
    drawPreview();
    showMsg($("textMsg"), "Добавлено в очередь", "ok");
  } catch (e) {
    showMsg($("textMsg"), e.message, "err");
  }
};

$("btnShowNow").onclick = async () => {
  try {
    showMsg($("textMsg"), "Отправка…", "info");
    await sendItems([readForm()], $("textMsg"));
    showMsg($("textMsg"), "Показано на ленте", "ok");
    toast("Текст отправлен");
  } catch (e) {
    showMsg($("textMsg"), e.message, "err");
  }
};

$("btnQueueSend").onclick = async () => {
  if (!state.queue.length) {
    showMsg($("textMsg"), "Очередь пуста", "err");
    return;
  }
  try {
    await sendItems(state.queue, $("textMsg"));
    toast("Очередь отправлена");
  } catch (e) {
    showMsg($("textMsg"), e.message, "err");
  }
};

$("btnQueueClear").onclick = () => {
  state.queue = [];
  renderQueue();
  drawPreview();
};

$("txtInput").addEventListener("input", drawPreview);
$("txtEffect").addEventListener("change", drawPreview);

/* -------------------------------------------------------------- демо-режим -- */
document.querySelectorAll(".scene").forEach(el => {
  el.onclick = async () => {
    if (!state.currentDevice) return;
    try {
      await api(`/api/devices/${encodeURIComponent(state.currentDevice)}/demo`, {
        method: "POST",
        body: JSON.stringify({ on: true, scene: parseInt(el.dataset.scene, 10) }),
      });
      showMsg($("demoMsg"), "Сцена запущена", "ok");
      await loadDevices();
    } catch (e) {
      showMsg($("demoMsg"), e.message, "err");
    }
  };
});

$("btnDemoAll").onclick = async () => {
  if (!state.currentDevice) return;
  try {
    await api(`/api/devices/${encodeURIComponent(state.currentDevice)}/demo`, {
      method: "POST", body: JSON.stringify({ on: true }),
    });
    showMsg($("demoMsg"), "Демо-режим включён: сцены идут по кругу", "ok");
    await loadDevices();
  } catch (e) {
    showMsg($("demoMsg"), e.message, "err");
  }
};

$("btnDemoOff").onclick = async () => {
  if (!state.currentDevice) return;
  try {
    await api(`/api/devices/${encodeURIComponent(state.currentDevice)}/demo`, {
      method: "POST", body: JSON.stringify({ on: false }),
    });
    showMsg($("demoMsg"), "Демо-режим выключен", "ok");
    await loadDevices();
  } catch (e) {
    showMsg($("demoMsg"), e.message, "err");
  }
};

/* ------------------------------------------------------ яркость и PIN ленты */
$("brightRange").addEventListener("input", e => {
  $("brightVal").textContent = e.target.value;
});

$("btnBright").onclick = async () => {
  if (!state.currentDevice) return;
  try {
    await api(`/api/devices/${encodeURIComponent(state.currentDevice)}/brightness`, {
      method: "POST", body: JSON.stringify({ value: parseInt($("brightRange").value, 10) }),
    });
    showMsg($("setMsg"), "Яркость применена", "ok");
    await loadDevices();
  } catch (e) {
    showMsg($("setMsg"), e.message, "err");
  }
};

$("btnDevPin").onclick = async () => {
  if (!state.currentDevice) return;
  const pin = $("devPin").value.trim();
  if (!/^\d{4}$/.test(pin)) {
    showMsg($("setMsg"), "PIN должен быть из 4 цифр", "err");
    return;
  }
  try {
    await api(`/api/devices/${encodeURIComponent(state.currentDevice)}/pin`, {
      method: "POST", body: JSON.stringify({ pin }),
    });
    showMsg($("setMsg"), pin === "0000" ? "PIN отключён" : "PIN изменён", "ok");
    $("devPin").value = "";
    await loadDevices();
  } catch (e) {
    showMsg($("setMsg"), e.message, "err");
  }
};

$("btnForget").onclick = async () => {
  if (!state.currentDevice) return;
  const d = currentDevice();
  if (!confirm("Убрать «" + (d ? d.name : state.currentDevice) + "» из списка?")) return;
  try {
    await api(`/api/devices/${encodeURIComponent(state.currentDevice)}`, { method: "DELETE" });
    state.currentDevice = null;
    state.queue = [];
    $("controlPanel").classList.add("hidden");
    await loadDevices();
    toast("Лента убрана");
  } catch (e) {
    showMsg($("setMsg"), e.message, "err");
  }
};

/* -------------------------------------------------------------- календарь -- */
async function loadSchedule() {
  try {
    const data = await api("/api/schedule");
    state.schedule = data.schedule || [];
    renderSchedule();
  } catch (e) {
    toast(e.message, true);
  }
}

const DAY_NAMES = ["Вс", "Пн", "Вт", "Ср", "Чт", "Пт", "Сб"];

function renderSchedule() {
  const box = $("schedList");
  if (!state.schedule.length) {
    box.innerHTML = '<div class="empty">Задач пока нет.</div>';
    return;
  }

  const sorted = [...state.schedule].sort((a, b) =>
    (a.Hour * 60 + a.Minute) - (b.Hour * 60 + b.Minute));

  box.innerHTML = "";
  sorted.forEach(t => {
    const time = String(t.Hour).padStart(2, "0") + ":" + String(t.Minute).padStart(2, "0");
    const days = (t.Weekdays || []).map(d => DAY_NAMES[d]).join(" ") || "разово";
    const text = (t.Items && t.Items[0]) ? t.Items[0].text : "";

    const el = document.createElement("div");
    el.className = "sched" + (t.Enabled ? "" : " off");
    el.innerHTML = `
      <div class="sched-time"><b>${time}</b><i>${days}</i></div>
      <div class="sched-meta">
        <div class="sched-name">${esc(t.Title)}</div>
        <div class="sched-sub">${esc(text)}</div>
        <div class="sched-days">
          <span>${esc(t.DeviceID)}</span>
          ${t.LastRun ? `<span>запуск: ${esc(t.LastRun)}</span>` : ""}
        </div>
      </div>
      <div class="sched-acts"></div>`;

    const acts = el.querySelector(".sched-acts");

    const run = document.createElement("button");
    run.className = "btn btn-sm btn-primary";
    run.textContent = "Запустить";
    run.onclick = async () => {
      try {
        await api(`/api/schedule/${t.ID}/run`, { method: "POST", body: "{}" });
        toast("Задача запущена");
        loadSchedule();
      } catch (e) { toast(e.message, true); }
    };
    acts.appendChild(run);

    const del = document.createElement("button");
    del.className = "btn btn-sm btn-danger";
    del.textContent = "✕";
    del.onclick = async () => {
      if (!confirm("Удалить задачу «" + t.Title + "»?")) return;
      try {
        await api(`/api/schedule/${t.ID}`, { method: "DELETE" });
        loadSchedule();
        toast("Задача удалена");
      } catch (e) { toast(e.message, true); }
    };
    acts.appendChild(del);

    box.appendChild(el);
  });
}

$("btnNewTask").onclick = () => {
  $("taskForm").classList.remove("hidden");
  $("taskFormTitle").textContent = "Новая задача";
  $("taskTitle").value = "";
  $("taskText").value = "";
  $("taskTime").value = "08:00";
  state.weekdays = new Set([1, 2, 3, 4, 5]);
  document.querySelectorAll("#weekdays button").forEach(b => {
    b.classList.toggle("on", state.weekdays.has(parseInt(b.dataset.d, 10)));
  });
  fillDeviceSelect("taskDevice");
  $("taskForm").scrollIntoView({ behavior: "smooth", block: "nearest" });
};

$("btnCancelTask").onclick = () => $("taskForm").classList.add("hidden");

document.querySelectorAll("#weekdays button").forEach(b => {
  b.onclick = () => {
    const d = parseInt(b.dataset.d, 10);
    if (state.weekdays.has(d)) state.weekdays.delete(d);
    else state.weekdays.add(d);
    b.classList.toggle("on", state.weekdays.has(d));
  };
});

$("btnSaveTask").onclick = async () => {
  const title = $("taskTitle").value.trim();
  const text = $("taskText").value.trim();
  const time = $("taskTime").value;
  const deviceId = $("taskDevice").value;

  if (!title) { showMsg($("taskMsg"), "Введите название", "err"); return; }
  if (!text) { showMsg($("taskMsg"), "Введите текст", "err"); return; }
  if (!deviceId) { showMsg($("taskMsg"), "Выберите ленту", "err"); return; }
  if (!state.weekdays.size) { showMsg($("taskMsg"), "Выберите хотя бы один день", "err"); return; }

  const [h, m] = time.split(":").map(Number);

  try {
    await api("/api/schedule", {
      method: "POST",
      body: JSON.stringify({
        title,
        device_id: deviceId,
        items: [{
          text,
          effect: parseInt($("taskEffect").value, 10),
          speed_px_s: parseFloat($("taskSpeed").value),
          pause_ms: 900,
        }],
        enabled: true,
        hour: h,
        minute: m,
        weekdays: [...state.weekdays],
        date: "",
      }),
    });
    showMsg($("taskMsg"), "Задача сохранена", "ok");
    $("taskForm").classList.add("hidden");
    loadSchedule();
    toast("Задача создана");
  } catch (e) {
    showMsg($("taskMsg"), e.message, "err");
  }
};

/* -------------------------------------------------------------------- код -- */
function updateGutter() {
  const lines = $("snippetCode").value.split("\n").length;
  $("gutter").textContent = Array.from({ length: Math.max(lines, 1) }, (_, i) => i + 1).join("\n");
}

$("snippetCode").addEventListener("input", updateGutter);
$("snippetCode").addEventListener("scroll", e => {
  $("gutter").scrollTop = e.target.scrollTop;
});
$("snippetCode").addEventListener("keydown", e => {
  if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) {
    e.preventDefault();
    $("btnRunCode").click();
  }
  if (e.key === "Tab") {
    e.preventDefault();
    const ta = e.target;
    const s = ta.selectionStart;
    ta.value = ta.value.slice(0, s) + "  " + ta.value.slice(ta.selectionEnd);
    ta.selectionStart = ta.selectionEnd = s + 2;
    updateGutter();
  }
});

$("btnRunCode").onclick = async () => {
  const code = $("snippetCode").value.trim();
  if (!code) { showMsg($("codeMsg"), "Код пуст", "err"); return; }
  if (!state.currentDevice) { showMsg($("codeMsg"), "Не выбрана лента", "err"); return; }

  // многострочный код = несколько команд по порядку
  const lines = code.split("\n").map(l => l.trim()).filter(Boolean);
  try {
    showMsg($("codeMsg"), "Отправка…", "info");
    let last = "";
    for (const line of lines) {
      const res = await api(`/api/devices/${encodeURIComponent(state.currentDevice)}/command`, {
        method: "POST", body: JSON.stringify({ cmd: line }),
      });
      last = res.result || "OK";
    }
    showMsg($("codeMsg"), "Выполнено: " + last, "ok");
    toast("Код отправлен на ленту");
    loadDevices();
  } catch (e) {
    showMsg($("codeMsg"), e.message, "err");
  }
};

$("btnSaveSnippet").onclick = async () => {
  const code = $("snippetCode").value.trim();
  const title = $("snippetTitle").value.trim() || "Без названия";
  if (!code) { showMsg($("codeMsg"), "Код пуст", "err"); return; }
  try {
    await api("/api/snippets", { method: "POST", body: JSON.stringify({ title, code }) });
    showMsg($("codeMsg"), "Код сохранён", "ok");
    $("snippetTitle").value = "";
    loadSnippets();
  } catch (e) {
    showMsg($("codeMsg"), e.message, "err");
  }
};

$("btnNewSnippet").onclick = () => {
  $("snippetCode").value = "";
  $("snippetTitle").value = "";
  updateGutter();
  $("snippetCode").focus();
};

async function loadSnippets() {
  try {
    const data = await api("/api/snippets");
    state.snippets = data.snippets || [];
    renderSnippets();
  } catch (e) { toast(e.message, true); }
}

function renderSnippets() {
  const box = $("snippetList");
  if (!state.snippets.length) {
    box.innerHTML = '<div class="empty">Сохранённых кодов нет.</div>';
    return;
  }
  box.innerHTML = "";
  state.snippets.forEach(sn => {
    const el = document.createElement("div");
    el.className = "snippet";
    el.innerHTML = `
      <div class="snippet-meta">
        <div class="snippet-name">${esc(sn.Title)}</div>
        <div class="snippet-code">${esc((sn.Code || "").split("\n")[0])}</div>
      </div>
      <div class="snippet-acts"></div>`;

    const acts = el.querySelector(".snippet-acts");

    const open = document.createElement("button");
    open.className = "btn btn-sm";
    open.textContent = "Открыть";
    open.onclick = () => {
      $("snippetCode").value = sn.Code;
      $("snippetTitle").value = sn.Title;
      updateGutter();
    };
    acts.appendChild(open);

    const del = document.createElement("button");
    del.className = "btn btn-sm btn-danger";
    del.textContent = "✕";
    del.onclick = async () => {
      if (!confirm("Удалить «" + sn.Title + "»?")) return;
      try {
        await api(`/api/snippets/${sn.ID}`, { method: "DELETE" });
        loadSnippets();
      } catch (e) { toast(e.message, true); }
    };
    acts.appendChild(del);

    box.appendChild(el);
  });
}

/* -------------------------------------------------------------- обновления -- */
async function loadUpdates() {
  try {
    const data = await api("/api/updates");
    state.updates = data.updates || [];
    $("curVersion").textContent = data.current || "3.0";
    renderUpdates();
  } catch (e) { toast(e.message, true); }
}

function renderUpdates() {
  const box = $("updateList");
  if (!state.updates.length) {
    box.innerHTML = '<div class="empty">Обновлений пока нет.</div>';
    return;
  }
  box.innerHTML = "";
  state.updates.forEach(u => {
    const el = document.createElement("div");
    el.className = "update";
    el.innerHTML = `
      <div class="update-head">
        <span class="update-ver">v${esc(u.Version)}</span>
        <span class="update-title">${esc(u.Title || "")}</span>
        <span class="update-date">${esc(u.Date || "")}</span>
      </div>
      ${u.Notes ? `<div class="update-notes">${esc(u.Notes)}</div>` : ""}
      ${u.URL ? `<div class="update-url">${esc(u.URL)}</div>` : ""}
      <div class="update-acts"></div>`;

    const acts = el.querySelector(".update-acts");

    if (u.URL) {
      const send = document.createElement("button");
      send.className = "btn btn-sm btn-primary";
      send.textContent = "Загрузить на ленту";
      send.onclick = () => {
        switchView("updates");
        $("otaMsg").className = "msg info";
        $("otaMsg").textContent =
          "Лента скачает файл: " + u.URL + "\nВыберите ленту и нажмите «Обновить ленту».";
      };
      acts.appendChild(send);
    }

    const del = document.createElement("button");
    del.className = "btn btn-sm btn-danger super-only";
    del.textContent = "Удалить";
    del.onclick = async () => {
      if (!confirm("Удалить запись v" + u.Version + "?")) return;
      try {
        await api(`/api/updates/${u.ID}`, { method: "DELETE" });
        loadUpdates();
      } catch (e) { toast(e.message, true); }
    };
    acts.appendChild(del);

    box.appendChild(el);
  });

  document.querySelectorAll(".super-only").forEach(el => {
    if (state.me) el.classList.toggle("hidden", !state.me.super);
  });
}

$("btnAddUpdate").onclick = async () => {
  const version = $("upVersion").value.trim();
  if (!version) { showMsg($("upMsg"), "Укажите версию", "err"); return; }
  try {
    await api("/api/updates", {
      method: "POST",
      body: JSON.stringify({
        version,
        title: $("upTitle").value.trim(),
        notes: $("upNotes").value.trim(),
        url: $("upURL").value.trim(),
        devices: [],
      }),
    });
    showMsg($("upMsg"), "Обновление добавлено в каталог", "ok");
    $("upVersion").value = "";
    $("upTitle").value = "";
    $("upNotes").value = "";
    $("upURL").value = "";
    loadUpdates();
  } catch (e) {
    showMsg($("upMsg"), e.message, "err");
  }
};

$("btnOTA").onclick = async () => {
  const device = $("otaDevice").value;
  const url = $("otaFile").value.trim();
  if (!device) { showMsg($("otaMsg"), "Выберите ленту", "err"); return; }
  if (!url.startsWith("http")) { showMsg($("otaMsg"), "Ссылка должна начинаться с http", "err"); return; }
  if (!confirm("Загрузить прошивку на ленту?\nНе выключайте питание во время обновления.")) return;

  try {
    showMsg($("otaMsg"), "Загрузка обновления…", "info");
    await api(`/api/devices/${encodeURIComponent(device)}/ota`, {
      method: "POST", body: JSON.stringify({ url }),
    });
    showMsg($("otaMsg"), "Команда отправлена. Лента перезагрузится через минуту.", "ok");
    toast("Обновление запущено");
  } catch (e) {
    showMsg($("otaMsg"), e.message, "err");
  }
};

/* ---------------------------------------------------------------- настройки */
$("btnPass").onclick = async () => {
  const oldPass = $("oldPass").value;
  const newPass = $("newPass").value;
  if (newPass.length < 6) { showMsg($("passMsg"), "Пароль короче 6 символов", "err"); return; }
  try {
    await api("/api/password", {
      method: "POST", body: JSON.stringify({ Old: oldPass, New: newPass }),
    });
    showMsg($("passMsg"), "Пароль изменён", "ok");
    $("oldPass").value = "";
    $("newPass").value = "";
  } catch (e) {
    showMsg($("passMsg"), e.message, "err");
  }
};

$("btnAppPin").onclick = async () => {
  const pin = $("appPin").value.trim();
  if (!/^\d{4}$/.test(pin)) { showMsg($("pinMsg"), "PIN — 4 цифры", "err"); return; }
  try {
    await api("/api/accounts/pin", { method: "POST", body: JSON.stringify({ Pin: pin }) });
    showMsg($("pinMsg"), "PIN приложения изменён на " + pin, "ok");
    $("appPin").value = "";
  } catch (e) {
    showMsg($("pinMsg"), e.message, "err");
  }
};

$("btnDocs").onclick = () => window.open("/docs.html", "_blank");

/* --------------------------------------------------------------- аккаунты -- */
async function loadAccounts() {
  try {
    const data = await api("/api/accounts");
    state.accounts = data.accounts || [];
    if (data.pin) $("appPin").placeholder = data.pin;
    renderAccounts();
  } catch (e) {
    toast(e.message, true);
  }
}

function renderAccounts() {
  const box = $("accList");
  if (!state.accounts.length) {
    box.innerHTML = '<div class="empty">Аккаунтов нет.</div>';
    return;
  }
  box.innerHTML = "";
  state.accounts.forEach(a => {
    const el = document.createElement("div");
    el.className = "acc";
    el.innerHTML = `
      <div class="avatar">${esc((a.username || "?")[0].toUpperCase())}</div>
      <div class="acc-meta">
        <div class="acc-name">${esc(a.username)}</div>
        <div class="acc-sub">создан ${esc(a.created || "—")}${a.last_seen ? " · вход " + esc(a.last_seen) : ""}</div>
      </div>
      <span class="role-tag ${a.role === "super" ? "role-super" : "role-operator"}">
        ${a.role === "super" ? "СУПЕР" : "ОПЕРАТОР"}
      </span>
      <div class="acc-acts"></div>`;

    const acts = el.querySelector(".acc-acts");
    if (a.username !== "SuperUser") {
      const del = document.createElement("button");
      del.className = "btn btn-sm btn-danger";
      del.textContent = "✕";
      del.onclick = async () => {
        if (!confirm("Удалить аккаунт " + a.username + "?")) return;
        try {
          await api(`/api/accounts/${encodeURIComponent(a.username)}`, { method: "DELETE" });
          loadAccounts();
          toast("Аккаунт удалён");
        } catch (e) { toast(e.message, true); }
      };
      acts.appendChild(del);
    }

    box.appendChild(el);
  });
}

$("btnAddAcc").onclick = async () => {
  const username = $("accUser").value.trim();
  const password = $("accPass").value;
  if (!username) { showMsg($("accMsg"), "Введите логин", "err"); return; }
  if (password.length < 6) { showMsg($("accMsg"), "Пароль от 6 символов", "err"); return; }
  try {
    await api("/api/accounts", {
      method: "POST",
      body: JSON.stringify({ username, password, role: $("accRole").value }),
    });
    showMsg($("accMsg"), "Аккаунт создан", "ok");
    $("accUser").value = "";
    $("accPass").value = "";
    loadAccounts();
  } catch (e) {
    showMsg($("accMsg"), e.message, "err");
  }
};

/* -------------------------------------------------------------- модальное -- */
let modalResolve = null;

function openModal({ title, desc, fields = [], okText = "OK" }) {
  return new Promise(resolve => {
    modalResolve = resolve;
    $("mTitle").textContent = title;
    $("mDesc").textContent = desc || "";
    $("mMsg").className = "msg";
    $("mOk").textContent = okText;

    const body = $("mBody");
    body.innerHTML = "";
    fields.forEach(f => {
      const l = document.createElement("label");
      l.textContent = f.label;
      body.appendChild(l);
      const inp = document.createElement("input");
      inp.type = f.type || "text";
      inp.id = "mf_" + f.name;
      inp.value = f.value || "";
      if (f.placeholder) inp.placeholder = f.placeholder;
      if (f.maxlength) inp.maxlength = f.maxlength;
      body.appendChild(inp);
    });

    $("modal").classList.remove("hidden");
    const first = body.querySelector("input");
    if (first) setTimeout(() => first.focus(), 80);

    const onKey = e => {
      if (e.key === "Enter") { e.preventDefault(); doOk(); }
      if (e.key === "Escape") doCancel();
    };
    document.addEventListener("keydown", onKey);

    function doOk() {
      const out = {};
      fields.forEach(f => {
        const el = $("mf_" + f.name);
        out[f.name] = el ? el.value.trim() : "";
      });
      const missing = fields.find(f => f.required && !out[f.name]);
      if (missing) { showMsg($("mMsg"), "Заполните: " + missing.label, "err"); return; }
      cleanup();
      resolve(out);
    }
    function doCancel() { cleanup(); resolve(null); }
    function cleanup() {
      document.removeEventListener("keydown", onKey);
      $("modal").classList.add("hidden");
      $("mOk").onclick = null;
      $("mCancel").onclick = null;
    }

    $("mOk").onclick = doOk;
    $("mCancel").onclick = doCancel;
  });
}

/* -------------------------------------------------------- предпросмотр ----- */
const FONT = {
  " ":[0,0,0,0,0],"!":[0,0,0x5F,0,0],"?":[2,1,0x51,9,6],
  ".":[0,0x60,0x60,0,0],",":[0,0x50,0x30,0,0],"-":[8,8,8,8,8],
  ":":[0,0x36,0x36,0,0],"№":[0x7F,4,0x7F,0x48,0x78],
  "0":[0x3E,0x51,0x49,0x45,0x3E],"1":[0,0x42,0x7F,0x40,0],
  "2":[0x42,0x61,0x51,0x49,0x46],"3":[0x21,0x41,0x45,0x4B,0x32],
  "4":[0x18,0x14,0x12,0x7F,0x10],"5":[0x27,0x45,0x45,0x45,0x39],
  "6":[0x3C,0x4A,0x49,0x49,0x30],"7":[1,0x71,9,5,3],
  "8":[0x36,0x49,0x49,0x49,0x36],"9":[6,0x49,0x49,0x29,0x1E],
  "A":[0x7E,0x11,0x11,0x11,0x7E],"B":[0x7F,0x49,0x49,0x49,0x36],
  "C":[0x3E,0x41,0x41,0x41,0x22],"D":[0x7F,0x41,0x41,0x22,0x1C],
  "E":[0x7F,0x49,0x49,0x49,0x41],"F":[0x7F,9,9,9,1],
  "G":[0x3E,0x41,0x49,0x49,0x7A],"H":[0x7F,8,8,8,0x7F],
  "I":[0,0x41,0x7F,0x41,0],"J":[0x20,0x40,0x41,0x3F,1],
  "K":[0x7F,8,0x14,0x22,0x41],"L":[0x7F,0x40,0x40,0x40,0x40],
  "M":[0x7F,2,0x0C,2,0x7F],"N":[0x7F,4,8,0x10,0x7F],
  "O":[0x3E,0x41,0x41,0x41,0x3E],"P":[0x7F,9,9,9,6],
  "Q":[0x3E,0x41,0x51,0x21,0x5E],"R":[0x7F,9,0x19,0x29,0x46],
  "S":[0x46,0x49,0x49,0x49,0x31],"T":[1,1,0x7F,1,1],
  "U":[0x3F,0x40,0x40,0x40,0x3F],"V":[0x1F,0x20,0x40,0x20,0x1F],
  "W":[0x7F,0x20,0x18,0x20,0x7F],"X":[0x63,0x14,8,0x14,0x63],
  "Y":[7,8,0x70,8,7],"Z":[0x61,0x51,0x49,0x45,0x43],
  "А":[0x7E,0x11,0x11,0x11,0x7E],"Б":[0x7F,0x49,0x49,0x49,0x31],
  "В":[0x7F,0x49,0x49,0x49,0x36],"Г":[0x7F,9,1,1,1],
  "Д":[0x7E,2,2,0x7E,1],"Е":[0x7F,0x49,0x49,0x49,0x41],
  "Ё":[0x7F,0x4B,0x49,0x4B,0x41],"Ж":[0x22,0x14,0x7F,0x14,0x22],
  "З":[0x26,0x49,0x49,0x49,0x36],"И":[0x7F,0x10,8,4,0x7F],
  "Й":[0x7D,0x12,0x0A,6,0x7F],"К":[0x7F,8,0x14,0x22,0x41],
  "Л":[0x7C,2,1,1,0x7E],"М":[0x7F,2,0x0C,2,0x7F],
  "Н":[0x7F,8,8,8,0x7F],"О":[0x3E,0x41,0x41,0x41,0x3E],
  "П":[0x7F,1,1,1,0x7F],"Р":[0x7F,9,9,9,6],
  "С":[0x3E,0x41,0x41,0x41,0x22],"Т":[1,1,0x7F,1,1],
  "У":[0x47,0x28,0x10,8,7],"Ф":[0x1C,0x22,0x7F,0x22,0x1C],
  "Х":[0x63,0x14,8,0x14,0x63],"Ц":[0x7F,0x40,0x40,0x40,0xFF],
  "Ч":[7,8,8,8,0x7F],"Ш":[0x7F,0x40,0x40,0x40,0x7F],
  "Щ":[0x7F,0x40,0x40,0x40,0xFF],"Ъ":[1,0x7F,0x41,0x41,0x3E],
  "Ы":[0x7F,0x41,0x3E,8,0x7F],"Ь":[0x7F,0x41,0x3E,0,0],
  "Э":[0x22,0x41,0x49,0x49,0x36],"Ю":[0x7F,8,0x3E,0x41,0x3E],
  "Я":[0x46,0x29,0x19,9,0x7F],
  "а":[0x20,0x54,0x54,0x54,0x78],"б":[0x7E,9,9,9,6],
  "в":[0x74,0x54,0x54,0x54,0x38],"г":[0x7C,4,4,4,4],
  "д":[0x7C,4,4,0x7C,2],"е":[0x38,0x54,0x54,0x54,0x38],
  "ё":[0x38,0x56,0x55,0x56,0x38],"ж":[0x44,0x28,0x7C,0x28,0x44],
  "з":[0x48,0x54,0x54,0x54,0x24],"и":[0x7C,0x20,0x10,8,0x7C],
  "й":[0x7C,0x22,0x12,0x0A,0x7C],"к":[0x7C,0x10,0x28,0x44,0],
  "л":[0x7C,4,4,4,0x78],"м":[0x7C,8,0x10,8,0x7C],
  "н":[0x7C,0x10,0x10,0x10,0x7C],"о":[0x38,0x44,0x44,0x44,0x38],
  "п":[0x7C,4,4,4,0x7C],"р":[0x7C,0x14,0x14,0x14,8],
  "с":[0x38,0x44,0x44,0x44,0x24],"т":[4,4,0x7C,4,4],
  "у":[0x4C,0x30,0x10,0x10,0x0C],"ф":[8,0x38,0x54,0x38,8],
  "х":[0x44,0x28,0x10,0x28,0x44],"ц":[0x7C,0x40,0x40,0x7C,0x80],
  "ч":[0x0C,0x10,0x10,0x10,0x7C],"ш":[0x7C,0x40,0x40,0x40,0x7C],
  "щ":[0x7C,0x40,0x40,0x40,0xFE],"ъ":[4,0x7C,0x40,0x40,0x7C],
  "ы":[0x7C,0x40,0x7C,0x10,0x7C],"ь":[0x7C,0x40,0x7C,0,0],
  "э":[0x24,0x44,0x54,0x54,0x38],"ю":[0x7C,0x10,0x38,0x44,0x38],
  "я":[0x44,0x2C,0x14,0x14,0x7C]
};

const CW = 96, CH = 8;

function drawPreview() {
  const cv = $("preview");
  if (!cv) return;
  const ctx = cv.getContext("2d");
  ctx.fillStyle = "#000";
  ctx.fillRect(0, 0, CW, CH);

  let text = $("txtInput").value.trim();
  if (!text && state.queue.length) text = state.queue[0].text;
  if (!text) { $("pvInfo").textContent = "—"; return; }

  const upper = text.toUpperCase();
  const effect = parseInt($("txtEffect").value, 10);
  const total = upper.length * 6;

  let x = 0;
  for (const ch of upper) {
    const g = FONT[ch] || FONT[" "] || [0, 0, 0, 0, 0];
    for (let col = 0; col < 5; col++) {
      const bits = g[col];
      for (let row = 0; row < 7; row++) {
        if (bits & (1 << row)) {
          const px = x + col;
          if (px >= 0 && px < CW) {
            let c = "#FFFFFF";
            if (effect === 1) c = ((px >> 2) % 2) ? "#5CFF9D" : "#FF7A7A";
            else if (effect === 2) c = "hsl(" + ((px * 3) % 360) + ",95%,62%)";
            else if (effect === 3) c = "#B9D7FF";
            ctx.fillStyle = c;
            ctx.fillRect(px, row, 1, 1);
          }
        }
      }
    }
    x += 6;
    if (x >= CW) break;
  }

  $("pvInfo").textContent = upper.length + " симв. · " + total + " px";
}


/* ============================================================ ПРОШИВКИ ==== */
async function loadFirmware() {
  try {
    const data = await api("/api/firmware/list");
    state.firmware = data.files || [];
    renderFirmware();
    fillFirmwareSelect();
  } catch (e) {
    showMsg($("fwMsg"), e.message, "err");
  }
}

function renderFirmware() {
  const box = $("fwList");
  if (!box) return;
  if (!state.firmware.length) {
    box.innerHTML = '<div class="empty">Файлов прошивки нет.</div>';
    return;
  }
  box.innerHTML = "";
  state.firmware.forEach(f => {
    const el = document.createElement("div");
    el.className = "file";
    el.innerHTML = `
      <div class="file-ico">▣</div>
      <div class="file-meta">
        <div class="file-name">${esc(f.file)}</div>
        <div class="file-sub">${fmtSize(f.size)} · ${esc(f.date)}</div>
      </div>
      <div class="file-acts"></div>`;

    const acts = el.querySelector(".file-acts");

    const send = document.createElement("button");
    send.className = "btn btn-sm btn-primary";
    send.textContent = "На ленту";
    send.onclick = () => {
      $("otaFile").value = f.file;
      switchView("updates");
      showMsg($("otaMsg"), "Файл выбран: " + f.file + ". Проверьте ленту и нажмите «Обновить ленту».",
              "info");
    };
    acts.appendChild(send);

    box.appendChild(el);
  });
}

function fillFirmwareSelect() {
  const sel = $("otaFile");
  if (!sel) return;
  sel.innerHTML = "";
  if (!state.firmware.length) {
    sel.innerHTML = '<option value="">Нет файлов</option>';
    return;
  }
  state.firmware.forEach(f => {
    const o = document.createElement("option");
    o.value = f.url;
    o.textContent = f.file;
    sel.appendChild(o);
  });
}

function fmtSize(n) {
  if (n < 1024) return n + " Б";
  if (n < 1048576) return (n / 1024).toFixed(0) + " КБ";
  return (n / 1048576).toFixed(1) + " МБ";
}

async function uploadFirmware(file) {
  if (!file) return;
  if (!file.name.toLowerCase().endsWith(".bin")) {
    showMsg($("fwMsg"), "Нужен файл с расширением .bin", "err");
    return;
  }

  showMsg($("fwMsg"), "Загрузка " + file.name + "…", "info");

  const fd = new FormData();
  fd.append("file", file);

  try {
    const res = await fetch("/api/firmware/upload", {
      method: "POST",
      body: fd,
      credentials: "same-origin",
    });
    const data = await res.json().catch(() => null);
    if (!res.ok) throw new Error((data && data.error) || ("HTTP " + res.status));

    showMsg($("fwMsg"),
      "Загружено: " + data.file + " (" + fmtSize(data.size) + "). " +
      "Теперь можно отправить на ленту.", "ok");
    toast("Прошивка загружена");
    await loadFirmware();
  } catch (e) {
    showMsg($("fwMsg"), e.message, "err");
  }
}

const dz = $("dropzone");
if (dz) {
  dz.onclick = () => $("fwInput").click();
  dz.addEventListener("dragover", e => { e.preventDefault(); dz.classList.add("hot"); });
  dz.addEventListener("dragleave", () => dz.classList.remove("hot"));
  dz.addEventListener("drop", e => {
    e.preventDefault();
    dz.classList.remove("hot");
    if (e.dataTransfer.files.length) uploadFirmware(e.dataTransfer.files[0]);
  });
}
const fwInput = $("fwInput");
if (fwInput) {
  fwInput.onchange = () => {
    if (fwInput.files.length) uploadFirmware(fwInput.files[0]);
    fwInput.value = "";
  };
}
const btnFwRefresh = $("btnFwRefresh");
if (btnFwRefresh) btnFwRefresh.onclick = loadFirmware;

/* ============================================================== СИСТЕМА === */
async function loadSystemInfo() {
  try {
    const d = await api("/api/devices");
    const devs = d.devices || [];
    $("sysDevices").textContent = devs.length + " (в сети: " + devs.filter(x => x.online).length + ")";

    const fw = await api("/api/firmware/list");
    $("sysFw").textContent = (fw.files || []).length;
    $("sysPort").textContent = location.port || "80";
  } catch (e) {
    toast(e.message, true);
  }
}

const btnCleanup = $("btnCleanup");
if (btnCleanup) btnCleanup.onclick = async () => {
  try {
    const res = await api("/api/system/cleanup", { method: "POST", body: "{}" });
    if (!res.removed || !res.removed.length) {
      showMsg($("cleanMsg"), "Мусора не найдено — всё чисто.", "ok");
    } else {
      showMsg($("cleanMsg"),
        "Удалено: " + res.removed.join(", ") + ". Освобождено " + fmtSize(res.freed) + ".", "ok");
    }
    loadFirmware();
    loadSystemInfo();
  } catch (e) {
    showMsg($("cleanMsg"), e.message, "err");
  }
};

const btnRecovery = $("btnRecovery");
if (btnRecovery) btnRecovery.onclick = () => {
  const word = prompt(
    "РЕЖИМ ВОССТАНОВЛЕНИЯ\n\n" +
    "Все аккаунты будут удалены, останется только:\n" +
    "  логин: SuperUser\n" +
    "  пароль: ShoolLampAdmin\n" +
    "  PIN: 2358\n\n" +
    "Ленты и задачи сохранятся.\n\n" +
    "Для подтверждения введите слово: ВОССТАНОВИТЬ"
  );
  if (word === null) return;
  if (word.trim().toUpperCase() !== "ВОССТАНОВИТЬ") {
    showMsg($("recMsg"), "Слово введено неверно. Действие отменено.", "err");
    return;
  }

  api("/api/system/recovery", {
    method: "POST",
    body: JSON.stringify({ confirm: "ВОССТАНОВИТЬ", full: false }),
  }).then(res => {
    showMsg($("recMsg"),
      "Готово. Вход: " + res.login + " / " + res.password + ", PIN " + res.pin +
      ". Страница перезагрузится.", "ok");
    setTimeout(() => location.reload(), 2600);
  }).catch(e => showMsg($("recMsg"), e.message, "err"));
};

const btnShutdown = $("btnShutdown");
if (btnShutdown) btnShutdown.onclick = async () => {
  if (!confirm("Остановить сервер?\n\nПанель управления закроется.\nЛенты продолжат показывать последнее задание.")) return;

  try {
    showMsg($("shutMsg"), "Останавливаю…", "info");
    await api("/api/system/shutdown", { method: "POST", body: JSON.stringify({ confirm: true }) });

    showMsg($("shutMsg"),
      "Сервер остановлен. Запустить снова: NYBanner_Control.exe → «Запустить сервер».", "ok");

    // сервер больше не отвечает — гасим интерфейс
    setTimeout(() => {
      document.body.innerHTML =
        '<div style="display:grid;place-items:center;min-height:100vh;font-family:system-ui;' +
        'background:#05080F;color:#EDF2FF;text-align:center;padding:24px;line-height:1.8">' +
        '<div><div style="font-size:44px;margin-bottom:14px">⏻</div>' +
        '<h2 style="margin:0 0 8px">Сервер остановлен</h2>' +
        '<p style="color:#7889B0;font-size:14px;margin:0">' +
        'Запустите <b>NYBanner_Control.exe</b> и нажмите «Запустить сервер»</p></div></div>';
    }, 1200);
  } catch (e) {
    showMsg($("shutMsg"), e.message, "err");
  }
};

/* ------------------------------------------------------------------ старт -- */
(async function boot() {
  try {
    const me = await api("/api/me");
    if (me.auth) {
      state.me = me;
      await enterApp();
    }
  } catch {}

  updateGutter();
  drawPreview();
  setInterval(() => {
    if (state.me && $("app").classList.contains("hidden") === false) loadDevices();
  }, 12000);
})();
