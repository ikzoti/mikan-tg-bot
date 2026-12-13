// Tab 5 (Settings & Diagnostics) + Global App Bootstrapper, Tabs, and Savebar.
"use strict";

(() => {
  const { $, el, clone, rpc, failText, showError, toast, copyText, ago, fmtTime, ask, bindApp } = K;

  let view = null;
  let savedSettings = null;
  let savedSettingsHash = "";
  let draftSettings = null;
  let saving = false;
  let statusEpoch = 0;
  let savebarTimer = null;
  let activeTab = "menu";
  let initialTabPicked = false;
  let sdkSaving = false;
  let hookSaving = false;
  let exporting = false;
  let clearingDLQ = false;
  const MAX_SAFE_CHAT_ID = 2 ** 52;

  function normalizeSettings(raw, deepCopy = true) {
    const s = deepCopy ? clone(raw || {}) : (raw || {});
    const look = s.look || {};
    const guard = s.guard || {};
    const screenMedia = {};
    for (const [k, m] of Object.entries(s.screen_media || {})) {
      if (m && m.kind) screenMedia[k] = { kind: String(m.kind).trim(), source: String(m.source || "").trim() };
    }
    return {
      look: {
        on: !!look.on,
        strip_emoji: !!look.strip_emoji,
        emoji: look.emoji || {},
        icons: look.icons || {},
        library: Array.isArray(look.library) ? look.library : [],
      },
      guard: {
        enabled: !!guard.enabled,
        msg_rate: Number(guard.msg_rate) || 1.5,
        msg_burst: Math.trunc(Number(guard.msg_burst)) || 6,
        link_max_attempts: Math.trunc(Number(guard.link_max_attempts)) || 5,
        link_window_min: Math.trunc(Number(guard.link_window_min)) || 10,
        transfer_cooldown_hours: Math.trunc(Number(guard.transfer_cooldown_hours)) || 6,
      },
      texts: s.texts || {},
      screen_media: screenMedia,
      subs_in_sub: !!s.subs_in_sub,
      hide_buy_device_sub: !!s.hide_buy_device_sub,
      hide_buy_device_devs: !!s.hide_buy_device_devs,
      test_chat: Math.trunc(Number(s.test_chat)) || 0,
    };
  }

  function settingsComparable(s) {
    return JSON.stringify(normalizeSettings(s, false));
  }

  function setSavedSettings(norm) {
    savedSettings = clone(norm);
    savedSettingsHash = settingsComparable(savedSettings);
  }

  function settingsDirty() {
    return !!(savedSettings && draftSettings && savedSettingsHash !== settingsComparable(draftSettings));
  }

  function updateSavebarNow() {
    clearTimeout(savebarTimer);
    savebarTimer = null;
    const parts = [];
    if (MenuTab.dirty()) parts.push("меню");
    if (NotifyTab.dirty()) parts.push("уведомления");
    if (settingsDirty()) parts.push("оформление и настройки");
    const bar = $("savebar");
    bar.hidden = parts.length === 0;
    if (parts.length) {
      $("savebar-text").textContent = "Несохранённые изменения: " + parts.join(", ");
    }
  }

  function updateSavebar() {
    clearTimeout(savebarTimer);
    savebarTimer = setTimeout(updateSavebarNow, 100);
  }

  function showTab(name) {
    activeTab = name;
    for (const b of document.querySelectorAll('.tabs [role="tab"]')) {
      b.setAttribute("aria-selected", String(b.dataset.tab === name));
    }
    for (const p of document.querySelectorAll(".tab-panel")) {
      p.hidden = p.dataset.panel !== name;
    }
    if (view) {
      $("setup-banner").hidden = !!view.sdk_ready || activeTab === "settings";
    }
    if (name === "broadcast") {
      BroadcastTab.load();
      BroadcastTab.syncPreview();
    } else if (name === "settings") {
      loadDiagnostics();
      MenuTab.syncPreview();
    } else if (name === "notify") {
      NotifyTab.syncPreview?.();
    } else if (name === "look") {
      LookTab.syncFromDraft();
      MenuTab.syncPreview();
    } else if (name === "menu") {
      MenuTab.syncPreview();
    }
  }

  function renderHeader(v) {
    const pill = $("state-pill");
    if (!v.loaded) {
      pill.className = "pill bad";
      pill.textContent = "Нет связи с KV";
    } else if (!v.sdk_ready) {
      pill.className = "pill warn";
      pill.textContent = "Нет подключения";
    } else if (!v.holder) {
      pill.className = "pill warn";
      pill.textContent = "Бот у другого аддона";
    } else {
      pill.className = "pill good";
      pill.textContent = "Работает";
    }

    $("holder-banner").hidden = !!v.holder;
    $("setup-banner").hidden = !!v.sdk_ready || activeTab === "settings";

    const ref = $("refused-banner");
    if (v.refused && v.refused.text) {
      ref.hidden = false;
      ref.textContent = `Telegram отклонил кастомное оформление (${ago(v.refused.at)}): ${v.refused.text} — сообщение отправлено в обычном виде.`;
    } else {
      ref.hidden = true;
    }

    const medErr = $("media-error-banner");
    if (medErr) {
      if (v.media_error && v.media_error.text) {
        medErr.hidden = false;
        medErr.textContent = `Telegram отклонил медиа-вложение (${ago(v.media_error.at)}): ${v.media_error.text} — экран открыт без картинки. Укажите прямую ссылку на файл (не веб-страницу) или Telegram file_id.`;
      } else {
        medErr.hidden = true;
      }
    }

    $("sdk-pill").className = "pill " + (v.sdk_ready ? "good" : "warn");
    $("sdk-pill").textContent = v.sdk_ready ? "Подключено" : "Не настроено";
    $("hook-pill").className = "pill " + (v.hook_ready ? "good" : "warn");
    $("hook-pill").textContent = v.hook_ready ? "Секрет задан" : "Не настроено";
    $("hook-url").value = v.webhook_url || "";
    $("version-info").textContent = "mikan-tg-bot " + (v.version || "dev");
  }

  function syncGuardFieldsDisabled(enabled) {
    const ids = ["guard-rate", "guard-burst", "guard-links", "guard-win", "guard-transfer"];
    for (const id of ids) $(id).disabled = !enabled;
    const box = $("guard-fields");
    if (box) box.style.opacity = enabled ? "" : "0.5";
  }

  function bindSettingsInputs(d) {
    $("test-chat").value = d.test_chat ? String(d.test_chat) : "";
    $("guard-enabled").checked = !!d.guard.enabled;
    $("guard-rate").value = String(d.guard.msg_rate || 1.5);
    $("guard-burst").value = String(d.guard.msg_burst || 6);
    $("guard-links").value = String(d.guard.link_max_attempts || 5);
    $("guard-win").value = String(d.guard.link_window_min || 10);
    $("guard-transfer").value = String(d.guard.transfer_cooldown_hours || 6);
    $("test-chat").disabled = false;
    $("guard-enabled").disabled = false;
    syncGuardFieldsDisabled(!!d.guard.enabled);
  }

  function renderDiagnostics(d) {
    const stats = $("diag-stats");
    const wh = d.webhook || { queue_count: 0, dlq: [], recent: [] };
    const gm = d.guard || {};
    const boxes = [
      ["Владение ботом", d.holder ? "Активен" : "Не передан", d.holder ? "good" : "warn"],
      ["В очереди вебхуков", String(wh.queue_count || 0), wh.queue_count > 10 ? "warn" : ""],
      ["Сбоев доставки", String((wh.dlq || []).length), (wh.dlq || []).length > 0 ? "bad" : "good"],
      ["Последний вебхук", ago(wh.last_received_at), ""],
      ["Отброшено групп", String(gm.dropped_non_private || 0), ""],
      ["Заблокировано флуда", String(gm.rate_limited || 0), ""],
      ["Остановлено перебора", String(gm.link_throttled || 0), ""],
    ];
    stats.replaceChildren(...boxes.map(([lbl, val, cls]) =>
      el("div", { class: "stat-box" },
        el("div", { class: "muted small", text: lbl }),
        el("div", { class: "stat-val", style: cls ? `color:var(--${cls})` : "", text: val }))));

    // DLQ section
    const dlqBox = $("diag-dlq");
    const dlq = wh.dlq || [];
    $("dlq-clear").hidden = dlq.length === 0;
    dlqBox.replaceChildren();
    if (!dlq.length) {
      dlqBox.append(el("p", { class: "empty small", text: "Очередь сбоев пуста — все вебхуки доставляются штатно." }));
    } else {
      for (const item of dlq) {
        const retryBtn = el("button", {
          type: "button", class: "btn tiny primary", text: "Повторить",
          onclick: async () => {
            retryBtn.disabled = true;
            const r = await rpc("POST", "/dlq/retry", { key: item.key }, 15000);
            if (r.status === 200 && r.body && typeof r.body === "object") {
              renderDiagnostics(r.body);
            } else {
              retryBtn.disabled = false;
              showError(failText(r));
            }
          },
        });
        const delBtn = el("button", {
          type: "button", class: "btn tiny danger", text: "Удалить",
          onclick: async () => {
            delBtn.disabled = true;
            const r = await rpc("POST", "/dlq/delete", { key: item.key }, 15000);
            if (r.status === 200 && r.body && typeof r.body === "object") {
              renderDiagnostics(r.body);
            } else {
              delBtn.disabled = false;
              showError(failText(r));
            }
          },
        });
        dlqBox.append(el("div", { class: "subcard gap-top-sm" },
          el("div", { class: "row between wrap" },
            el("div", { class: "row wrap" },
              el("code", { text: item.event?.type || "corrupt" }),
              el("span", { class: "badge bad", text: `ID #${item.event?.id || item.key} · попыток: ${item.attempts}` }),
              el("span", { class: "muted small", text: fmtTime(item.failed_at) })),
            el("div", { class: "row" }, retryBtn, delBtn)),
          el("div", { class: "small gap-top-sm", style: "color:var(--bad)", text: item.last_err })));
      }
    }

    // Recent webhook log table
    const recBox = $("diag-recent");
    const recent = wh.recent || [];
    recBox.replaceChildren();
    if (!recent.length) {
      recBox.append(el("p", { class: "empty small", text: "События вебхуков с момента запуска ещё не поступали." }));
      return;
    }
    const statusMap = { delivered: ["Доставлен", "good"], retry: ["Повтор", "warn"], dlq: ["Сбой", "bad"], test: ["Тест", "accent"], ignored: ["Пропущен", ""] };
    const table = el("table", { class: "log-table" },
      el("thead", {}, el("tr", {}, el("th", { text: "Время" }), el("th", { text: "Событие" }), el("th", { text: "Статус" }), el("th", { text: "Детали" }))),
      el("tbody", {}, ...recent.slice(0, 25).map((e) => {
        const [stTxt, stCls] = Object.prototype.hasOwnProperty.call(statusMap, e.status) ? statusMap[e.status] : [e.status, ""];
        return el("tr", {},
          el("td", { text: fmtTime(e.at) }),
          el("td", {}, el("code", { text: e.type })),
          el("td", {}, el("span", { class: "badge " + stCls, text: stTxt })),
          el("td", { class: "muted", text: e.error || (e.attempts ? "попытка " + e.attempts : "OK") }));
      })));
    recBox.append(table);
  }

  async function loadDiagnostics() {
    const r = await rpc("GET", "/diagnostics", undefined, 15000);
    if (r.status === 200 && r.body && typeof r.body === "object") renderDiagnostics(r.body);
  }

  function applyStatus(v, force = false) {
    if (!v || typeof v !== "object") return;
    view = v;
    renderHeader(v);
    $("goto-sys-screens").disabled = false;
    const incomingSettings = normalizeSettings(v.settings || v.defaults);
    const incomingHash = settingsComparable(incomingSettings);
    const serverChanged = !savedSettings || incomingHash !== savedSettingsHash;
    if (force || !savedSettings || (serverChanged && !settingsDirty())) {
      setSavedSettings(incomingSettings);
      draftSettings = clone(incomingSettings);
      bindSettingsInputs(draftSettings);
      LookTab.bindDraft(v, draftSettings);
      MenuTab.bindSettings(draftSettings);
    } else {
      setSavedSettings(incomingSettings);
      LookTab.updateView(v);
    }
    MenuTab.applyView(v, force);
    NotifyTab.applyView(v, force);
    BroadcastTab.applyView(v);
    if (!initialTabPicked) {
      initialTabPicked = true;
      showTab(v.sdk_ready ? "menu" : "settings");
    }
    updateSavebarNow();
    $("app").setAttribute("aria-busy", "false");
  }

  async function loadStatus(first) {
    if (!first && saving) return;
    const epoch = statusEpoch;
    const r = first ? await rpc("GET", "/status", undefined, 2500, 8) : await rpc("GET", "/status", undefined, 20000);
    if (r.status !== 200 || !r.body || typeof r.body !== "object") {
      showError(failText(r));
      return;
    }
    // Discard stale background poll results if a save started or finished while this GET was in flight.
    if (!first && (saving || epoch !== statusEpoch)) return;
    showError("");
    applyStatus(r.body, first);
  }

  async function saveAll() {
    if (saving) return;
    saving = true;
    statusEpoch++;
    $("save-btn").disabled = true;
    showError("");
    try {
      let latest = view;
      if (settingsDirty()) {
        const payload = clone(draftSettings);
        const r = await rpc("PUT", "/settings", payload, 20000, 2);
        if (r.status !== 200 || !r.body || typeof r.body !== "object") { showError(failText(r)); return; }
        latest = r.body;
        view = latest;
        const norm = normalizeSettings(latest.settings || latest.defaults);
        setSavedSettings(norm);
        draftSettings = clone(norm);
        bindSettingsInputs(draftSettings);
        LookTab.bindDraft(latest, draftSettings);
        MenuTab.bindSettings(draftSettings);
        renderHeader(latest);
      }
      if (MenuTab.dirty()) {
        const payload = clone(MenuTab.getDraft());
        const r = await rpc("PUT", "/menu", payload, 20000, 2);
        if (r.status !== 200 || !r.body || typeof r.body !== "object") { showError(failText(r)); return; }
        latest = r.body;
        view = latest;
        MenuTab.applyView(latest, true);
        renderHeader(latest);
      }
      if (NotifyTab.dirty()) {
        const payload = clone(NotifyTab.getDraft());
        const r = await rpc("PUT", "/auto", payload, 20000, 2);
        if (r.status !== 200 || !r.body || typeof r.body !== "object") { showError(failText(r)); return; }
        latest = r.body;
        view = latest;
        NotifyTab.applyView(latest, true);
        renderHeader(latest);
      }
      if (latest) {
        view = latest;
        renderHeader(latest);
      }
      updateSavebarNow();
      toast("Сохранено");
    } finally {
      statusEpoch++;
      saving = false;
      $("save-btn").disabled = false;
      updateSavebarNow();
    }
  }

  bindApp({
    getView: () => view,
    getMenu: () => MenuTab.getDraft(),
    getSettings: () => draftSettings,
    getLibrary: () => (draftSettings && draftSettings.look && draftSettings.look.library) || [],
    getTestChat: () => (draftSettings && draftSettings.test_chat) || 0,
    onDirty: updateSavebar,
  });

  MenuTab.init(updateSavebar, () => {
    showTab("look");
    const lookPanel = document.querySelector('[data-panel="look"]');
    const emojiBtn = lookPanel && lookPanel.querySelector('.subtab[data-subtab="emoji"]');
    if (emojiBtn) emojiBtn.click();
    const det = $("sys-icons-details");
    if (det) {
      det.open = true;
      det.scrollIntoView({ behavior: "smooth", block: "nearest" });
    }
  });
  NotifyTab.init(updateSavebar);
  BroadcastTab.init();
  LookTab.init(() => {
    updateSavebar();
    if (activeTab === "look" || activeTab === "menu") MenuTab.syncPreview();
  });

  for (const b of document.querySelectorAll('.tabs [role="tab"]')) {
    b.onclick = () => showTab(b.dataset.tab);
  }
  const settingsPanel = document.querySelector('[data-panel="settings"]');
  for (const btn of settingsPanel.querySelectorAll(".subtab")) {
    btn.onclick = () => {
      for (const b of settingsPanel.querySelectorAll(".subtab")) b.classList.toggle("active", b === btn);
      for (const p of settingsPanel.querySelectorAll(".subpanel")) p.hidden = p.dataset.subpanel !== btn.dataset.subtab;
      if (btn.dataset.subtab === "guard") loadDiagnostics();
    };
  }
  $("goto-settings").onclick = () => showTab("settings");
  $("goto-sys-screens").onclick = () => { showTab("menu"); MenuTab.openSystemScreen("sub"); };
  $("save-btn").onclick = saveAll;
  $("revert-btn").onclick = () => {
    if (savedSettings) {
      draftSettings = clone(savedSettings);
      bindSettingsInputs(draftSettings);
      LookTab.bindDraft(view, draftSettings);
      MenuTab.bindSettings(draftSettings);
    }
    MenuTab.revert();
    NotifyTab.revert();
    showError("");
    updateSavebarNow();
  };

  // Guard & Test Chat inputs
  $("test-chat").oninput = () => {
    if (!draftSettings) return;
    const v = $("test-chat").value.trim();
    const num = /^\d+$/.test(v) ? Number(v) : 0;
    const valid = v === "" || (Number.isSafeInteger(num) && num > 0 && num <= MAX_SAFE_CHAT_ID);
    draftSettings.test_chat = valid && num > 0 ? num : 0;
    $("test-chat").classList.toggle("invalid", !valid);
    updateSavebar();
  };
  $("guard-enabled").onchange = () => {
    if (!draftSettings) return;
    draftSettings.guard.enabled = $("guard-enabled").checked;
    syncGuardFieldsDisabled(draftSettings.guard.enabled);
    updateSavebar();
  };
  $("guard-rate").oninput = () => { if (!draftSettings) return; draftSettings.guard.msg_rate = Number($("guard-rate").value) || 1.5; updateSavebar(); };
  $("guard-burst").oninput = () => { if (!draftSettings) return; draftSettings.guard.msg_burst = Math.trunc(Number($("guard-burst").value)) || 6; updateSavebar(); };
  $("guard-links").oninput = () => { if (!draftSettings) return; draftSettings.guard.link_max_attempts = Math.trunc(Number($("guard-links").value)) || 5; updateSavebar(); };
  $("guard-win").oninput = () => { if (!draftSettings) return; draftSettings.guard.link_window_min = Math.trunc(Number($("guard-win").value)) || 10; updateSavebar(); };
  $("guard-transfer").oninput = () => { if (!draftSettings) return; draftSettings.guard.transfer_cooldown_hours = Math.trunc(Number($("guard-transfer").value)) || 6; updateSavebar(); };

  // SDK & Webhook Integration controls (button onclick + Enter — Mikan iframe sandbox omits allow-forms)
  async function saveSDK() {
    if (sdkSaving) return;
    const base = $("sdk-base").value.trim();
    const key = $("sdk-key").value.trim();
    if (!base || !key) {
      $("sdk-result").textContent = "Укажите HTTPS-адрес API (до /api/v1) и API-ключ (mk_…).";
      return;
    }
    sdkSaving = true;
    $("sdk-save").disabled = true;
    $("sdk-result").textContent = "Проверяю подключение…";
    try {
      const r = await rpc("PUT", "/integration", { base, key }, 20000);
      if (r.status === 200) {
        $("sdk-key").value = "";
        $("sdk-result").textContent = "✅ Подключение сохранено.";
        await loadStatus(false);
        loadDiagnostics();
      } else {
        $("sdk-result").textContent = failText(r);
      }
    } finally {
      sdkSaving = false;
      $("sdk-save").disabled = false;
    }
  }

  async function saveHook() {
    if (hookSaving) return;
    const secret = $("hook-secret").value.trim();
    if (!secret) {
      $("hook-result").textContent = "Введите секрет вебхука (whsec_…).";
      return;
    }
    hookSaving = true;
    $("hook-save").disabled = true;
    $("hook-result").textContent = "Сохраняю…";
    try {
      const r = await rpc("PUT", "/integration", { secret }, 20000);
      if (r.status === 200) {
        $("hook-secret").value = "";
        $("hook-result").textContent = "✅ Секрет сохранён. Нажмите «Отправить тест» в панели Mikan.";
        await loadStatus(false);
        loadDiagnostics();
      } else {
        $("hook-result").textContent = failText(r);
      }
    } finally {
      hookSaving = false;
      $("hook-save").disabled = false;
    }
  }

  $("sdk-save").onclick = saveSDK;
  $("hook-save").onclick = saveHook;
  for (const id of ["sdk-base", "sdk-key"]) {
    $(id).addEventListener("keydown", (ev) => { if (ev.key === "Enter") { ev.preventDefault(); saveSDK(); } });
  }
  $("hook-secret").addEventListener("keydown", (ev) => { if (ev.key === "Enter") { ev.preventDefault(); saveHook(); } });

  $("hook-copy").onclick = () => copyText($("hook-url").value, $("hook-url"), "Адрес скопирован");

  // Diagnostics controls
  $("diag-refresh").onclick = loadDiagnostics;
  $("dlq-clear").onclick = () => ask($("dlq-clear"), "Удалить все события из очереди сбоев?", async () => {
    if (clearingDLQ) return;
    clearingDLQ = true;
    $("dlq-clear").disabled = true;
    try {
      const r = await rpc("POST", "/dlq/clear", {}, 15000);
      if (r.status === 200 && r.body && typeof r.body === "object") renderDiagnostics(r.body);
      else showError(failText(r));
    } finally {
      clearingDLQ = false;
      $("dlq-clear").disabled = false;
    }
  }, "Очистить");

  // Backup Export / Import
  let lastExport = "";
  let sendingBackup = false;
  $("export-btn").onclick = async () => {
    if (exporting) return;
    exporting = true;
    $("export-btn").disabled = true;
    $("export-state").textContent = "";
    try {
      const r = await rpc("GET", "/export", undefined, 20000);
      if (r.status !== 200 || !r.body || typeof r.body !== "object") { showError(failText(r)); return; }
      lastExport = JSON.stringify(r.body, null, 2);
      $("export-text").value = lastExport;
      $("export-text").hidden = false;
      $("export-copy").hidden = false;
      // Mikan renders addon UI inside <iframe sandbox="allow-scripts"> without allow-downloads;
      // keep direct download available outside opaque sandboxed iframes.
      $("export-download").hidden = window.origin === "null";
      if (window.origin === "null") {
        $("export-state").textContent = "Готово. Песочница панели Mikan не даёт браузеру скачивать файлы напрямую — используйте «Отправить .json в Telegram» или «Скопировать».";
      }
    } finally {
      exporting = false;
      $("export-btn").disabled = false;
    }
  };
  $("export-tg").onclick = async () => {
    if (sendingBackup) return;
    const chat = Number(draftSettings?.test_chat || 0);
    if (!chat) {
      $("export-state").textContent = "Укажите свой Telegram ID в блоке «Тестовые сообщения» (подвкладка «API и вебхуки»).";
      return;
    }
    sendingBackup = true;
    $("export-tg").disabled = true;
    $("export-state").textContent = "Отправляю файл в Telegram…";
    try {
      const r = await rpc("POST", "/export/telegram", { chat }, 30000);
      if (r.status === 200) {
        const fname = (r.body && r.body.filename) || "mikan-tg-bot-settings.json";
        $("export-state").textContent = `✅ Файл ${fname} отправлен в Telegram.`;
        toast("Бэкап отправлен в Telegram");
      } else {
        $("export-state").textContent = failText(r);
      }
    } finally {
      sendingBackup = false;
      $("export-tg").disabled = false;
    }
  };
  $("export-download").onclick = () => {
    const blob = new Blob([lastExport], { type: "application/json" });
    const url = URL.createObjectURL(blob);
    const a = el("a", { href: url, download: "mikan-tg-bot-settings.json", style: "display:none" });
    document.body.append(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 15000);
    if (window.origin === "null") {
      $("export-state").textContent = "Если скачивание не началось, песочница панели Mikan его блокирует — используйте «Отправить .json в Telegram» или «Скопировать».";
    }
  };
  $("export-copy").onclick = () => copyText(lastExport, $("export-text"), "JSON скопирован");
  $("import-file").onchange = async (ev) => {
    const f = ev.target.files?.[0];
    if (!f) return;
    $("import-file-name").textContent = f.name;
    try {
      $("import-text").value = await f.text();
    } catch (e) {
      $("import-state").textContent = "Не удалось прочитать файл: " + (e?.message || e);
    } finally {
      ev.target.value = "";
    }
  };
  $("import-btn").onclick = async () => {
    if ($("import-btn").disabled) return;
    let parsed;
    try { parsed = JSON.parse($("import-text").value); } catch (e) {
      $("import-state").textContent = "Некорректный JSON: " + e.message;
      return;
    }
    $("import-btn").disabled = true;
    $("import-state").textContent = "Загружаю…";
    try {
      const r = await rpc("POST", "/import", parsed, 20000);
      if (r.status === 200 && r.body && typeof r.body === "object") {
        $("import-state").textContent = "✅ Настройки загружены и сохранены.";
        $("import-text").value = "";
        statusEpoch++;
        applyStatus(r.body, true);
      } else {
        $("import-state").textContent = failText(r);
      }
    } finally {
      $("import-btn").disabled = false;
    }
  };

  // Start lifecycle (Mikan iframe requires waiting for load before first postMessage RPC)
  let busy = false;
  const run = async (first) => {
    if (busy) return;
    busy = true;
    try { await loadStatus(first); } finally { busy = false; }
  };
  const go = () => setTimeout(() => run(true), 120);
  if (document.readyState === "complete") go();
  else window.addEventListener("load", go, { once: true });
  setInterval(() => { if (!document.hidden) run(false); }, 15000);
})();
