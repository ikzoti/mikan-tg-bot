// Tab 1: Unified Menu & System Screens Constructor with Live Interactive Telegram Preview.
"use strict";

window.MenuTab = (() => {
  const { $, el, clone, newID, ask, attachment, mediaEditor, markdownToolbar, rowsEditor, setLivePreview } = K;

  // System screens rendered by Mikan (templates live in settings.texts, media in settings.screen_media).
  const SYS_SCREENS = [
    {
      key: "sub",
      name: "Подписка",
      short: "Статус, срок, трафик, новая ссылка",
      tpl: "sub.screen",
      buttonsNote: "Кнопки «Докупить трафик», «Новая ссылка», «Убрать из бота» и «Назад» создаёт панель Mikan.",
    },
    {
      key: "subs",
      name: "Мои подписки",
      short: "Переключение, если подписок несколько",
      tpl: "subs.screen",
      itemTpl: "subs.item",
      itemTitle: "Как выглядит одна подписка в списке",
      buttonsNote: "Кнопки переключения подписок и «Назад» создаёт панель Mikan. Кнопку «Мои подписки» в главном меню можно добавить вручную (действие «Мои подписки») или оставить автоматической внизу.",
    },
    {
      key: "connect",
      name: "Подключить устройство",
      short: "Инструкция, копирование ссылки и QR",
      tpl: "connect.screen",
      buttonsNote: "Кнопки «Скопировать ссылку», «QR-код», «Страница подписки» и «Назад» добавляются автоматически.",
    },
    {
      key: "devices",
      name: "Устройства",
      short: "Список привязанных устройств и отвязка",
      tpl: "devices.screen",
      itemTpl: "devices.item",
      itemTitle: "Как выглядит одно устройство в списке",
      buttonsNote: "Кнопки отвязки устройств (❌) и «Назад» создаёт панель Mikan.",
    },
    {
      key: "shop",
      name: "Покупка и продление",
      short: "Список тарифов для покупки и продления",
      tpl: "shop.list",
      itemTpl: "shop.item",
      itemTitle: "Как выглядит один тариф в списке",
      buttonsNote: "Кнопки тарифов, «Поддержка» и «Назад» создаёт панель Mikan.",
    },
    {
      key: "tariff",
      name: "Выбранный тариф",
      short: "Выбор срока и способа оплаты тарифа",
      tpl: "shop.tariff",
      buttonsNote: "Кнопки сроков, провайдеров оплаты и «Назад» создаёт панель Mikan.",
    },
    {
      key: "traffic",
      name: "Пакеты трафика",
      short: "Меню докупки дополнительных ГБ",
      tpl: "traffic.screen",
      itemTpl: "traffic.item",
      itemTitle: "Как выглядит один пакет трафика",
      buttonsNote: "Кнопки пакетов трафика и «Назад» создаёт панель Mikan.",
    },
  ];

  const ACTION_TO_SYS = {
    sub: "sub",
    subs: "subs",
    connect: "connect",
    devices: "devices",
    buy: "shop",
    renew: "shop",
    traffic: "traffic",
  };

  let view = null;
  let saved = null;
  let draft = null;
  let settingsDraft = null;
  let selectedKind = "custom"; // "custom" | "system"
  let selectedId = "";
  let previewHistory = []; // [{ kind, id }]
  let sim = { status: "", tariff: "", sample: true };
  let onChange = () => {};
  let onOpenLook = () => {};

  function comparable(m) {
    return JSON.stringify({
      on: !!m.on,
      main: m.main || "",
      expired: m.expired || "",
      welcome: m.welcome || "",
      screens: (m.screens || []).map((s) => ({
        id: s.id,
        name: s.name || "",
        text: s.text || "",
        media: s.media || null,
        back: !!s.back,
        rows: s.rows || [],
      })),
    });
  }

  function dirty() {
    return !!(saved && draft && comparable(saved) !== comparable(draft));
  }

  function getDraft() { return draft; }

  function textMeta(key) {
    return ((view && view.texts) || []).find((t) => t.key === key) || null;
  }

  function parseVarKeys(varsStr) {
    const out = [];
    for (const m of String(varsStr || "").matchAll(/\{([a-z0-9_]+)\}/g)) {
      if (!out.includes(m[1])) out.push(m[1]);
    }
    return out;
  }

  function analyzeGraph(m) {
    const ids = new Set((m.screens || []).map((s) => s.id));
    const incoming = new Map();
    const outgoing = new Map();
    const broken = [];
    for (const id of ids) {
      incoming.set(id, 0);
      outgoing.set(id, []);
    }
    for (const s of m.screens || []) {
      for (const row of s.rows || []) {
        for (const b of row) {
          if (b.do === "screen") {
            if (!b.to || !ids.has(b.to)) {
              broken.push({ from: s.name || s.id, label: b.label || "…", to: b.to || "(пусто)" });
            } else {
              incoming.set(b.to, (incoming.get(b.to) || 0) + 1);
              outgoing.get(s.id).push(b.to);
            }
          }
        }
      }
    }
    const roots = new Set([m.main, m.expired, m.welcome].filter((x) => x && ids.has(x)));
    const reachable = new Set();
    const queue = [...roots];
    while (queue.length) {
      const cur = queue.shift();
      if (reachable.has(cur)) continue;
      reachable.add(cur);
      for (const nxt of outgoing.get(cur) || []) {
        if (!reachable.has(nxt)) queue.push(nxt);
      }
    }
    const orphans = [...ids].filter((id) => !reachable.has(id));
    return { incoming, outgoing, broken, orphans, roots };
  }

  function fillRootSelect(selectEl, value, allowEmpty, emptyLabel) {
    selectEl.replaceChildren();
    if (allowEmpty) selectEl.append(el("option", { value: "", text: emptyLabel }));
    for (const s of draft.screens || []) {
      selectEl.append(el("option", { value: s.id, text: (s.name || s.id) + " (" + s.id + ")" }));
    }
    selectEl.value = value || "";
  }

  function renderRoots() {
    $("menu-on").checked = !!draft.on;
    $("menu-on").disabled = false;
    $("menu-starter").disabled = false;
    $("screen-add").disabled = false;
    fillRootSelect($("menu-main"), draft.main, true, "— выберите главный экран —");
    fillRootSelect($("menu-expired"), draft.expired, true, "— как главное меню —");
    fillRootSelect($("menu-welcome"), draft.welcome, true, "— стандартное приветствие —");
    $("menu-main").disabled = false;
    $("menu-expired").disabled = false;
    $("menu-welcome").disabled = false;
  }

  function renderSystemList() {
    const box = $("sys-screen-list");
    if (!box) return;
    box.replaceChildren();
    const texts = (settingsDraft && settingsDraft.texts) || {};
    const mediaMap = (settingsDraft && settingsDraft.screen_media) || {};

    for (const sys of SYS_SCREENS) {
      const hasText = Boolean((texts[sys.tpl] || "").trim() || (sys.itemTpl && (texts[sys.itemTpl] || "").trim()));
      const med = mediaMap[sys.key];
      const hasMedia = Boolean(med && med.kind && med.source);
      const isActive = selectedKind === "system" && selectedId === sys.key;

      const badges = [];
      if (hasText) badges.push(el("span", { class: "badge accent", text: "Свой текст" }));
      if (hasMedia) badges.push(el("span", { class: "badge good", text: "Медиа" }));
      if (sys.key === "sub" && settingsDraft && settingsDraft.subs_in_sub) badges.push(el("span", { class: "badge good", text: "+ Подписки" }));
      if (sys.key === "subs" && settingsDraft && settingsDraft.subs_in_sub) badges.push(el("span", { class: "badge", text: "В «Подписке»" }));

      box.append(el("button", {
        type: "button",
        class: "screen-item" + (isActive ? " active" : ""),
        onclick: () => {
          selectedKind = "system";
          selectedId = sys.key;
          previewHistory = [];
          renderSidebar();
          renderEditor();
        },
      },
        el("div", { class: "screen-item-top" },
          el("span", { text: sys.name }),
          el("code", { text: sys.key })),
        badges.length ? el("div", { class: "badges" }, badges) : null,
        el("div", { class: "muted small", text: sys.short })));
    }
  }

  function renderSidebar() {
    const box = $("screen-list");
    const health = $("menu-health");
    box.replaceChildren();
    health.replaceChildren();

    const screens = (draft && draft.screens) || [];
    const hasScreens = screens.length > 0;
    $("menu-populated").hidden = !hasScreens;
    $("menu-empty").hidden = hasScreens;
    $("menu-on-wrap").hidden = !hasScreens;
    $("menu-starter").hidden = !hasScreens;

    if (hasScreens) {
      const g = analyzeGraph(draft);
      if (g.broken.length) {
        health.append(el("div", { class: "banner bad small", text: "Битых ссылок на разделы: " + g.broken.length }));
      } else if (g.orphans.length) {
        health.append(el("div", { class: "banner warn small", text: "Недостижимых разделов (нет кнопок входа): " + g.orphans.length }));
      } else {
        health.append(el("div", { class: "pill good", text: "✓ Все разделы связаны корректно" }));
      }

      if (selectedKind === "custom" && !screens.some((s) => s.id === selectedId)) {
        selectedId = draft.main || screens[0].id;
      }

      for (const s of screens) {
        const badges = [];
        if (s.id === draft.main) badges.push(el("span", { class: "badge accent", text: "Главное" }));
        if (s.id === draft.expired) badges.push(el("span", { class: "badge warn", text: "Истёкшая" }));
        if (s.id === draft.welcome) badges.push(el("span", { class: "badge good", text: "Первый экран" }));
        if (attachment(s)) badges.push(el("span", { class: "badge good", text: "Медиа" }));
        if (g.orphans.includes(s.id)) badges.push(el("span", { class: "badge bad", text: "Нет входа" }));

        const btnCount = (s.rows || []).reduce((acc, r) => acc + r.length, 0);
        const outTargets = [...new Set(g.outgoing.get(s.id) || [])];
        const isActive = selectedKind === "custom" && s.id === selectedId;

        box.append(el("button", {
          type: "button",
          class: "screen-item" + (isActive ? " active" : ""),
          onclick: () => {
            selectedKind = "custom";
            selectedId = s.id;
            previewHistory = [];
            renderSidebar();
            renderEditor();
          },
        },
          el("div", { class: "screen-item-top" },
            el("span", { text: s.name || s.id }),
            el("code", { text: s.id })),
          badges.length ? el("div", { class: "badges" }, badges) : null,
          el("div", { class: "muted small", text: "Кнопок: " + btnCount + (outTargets.length ? " · ведёт в: " + outTargets.join(", ") : "") })));
      }
    }
    renderSystemList();
  }

  function applyLineDrop(tpl, vars) {
    return String(tpl || "")
      .replace(/\r\n/g, "\n")
      .split("\n")
      .filter((line) => {
        for (const m of line.matchAll(/\{([a-z0-9_]+)\}/g)) {
          if (Object.prototype.hasOwnProperty.call(vars, m[1]) && !String(vars[m[1]] || "").trim()) {
            return false;
          }
        }
        return true;
      })
      .join("\n")
      .replace(/\n{3,}/g, "\n\n")
      .trim();
  }

  function fillPlainVars(tpl, vars) {
    return applyLineDrop(tpl, vars).replace(/\{([a-z0-9_]+)\}/g, (m, k) => (vars[k] != null ? vars[k] : m));
  }

  function sysButton(key, label, extra = {}) {
    const ic = (settingsDraft && settingsDraft.look && settingsDraft.look.icons && settingsDraft.look.icons[key]) || {};
    return { label, icon: ic.id || "", style: ic.style || "", ...extra };
  }

  function buildSystemPreview(sys) {
    const texts = (settingsDraft && settingsDraft.texts) || {};
    const mediaMap = (settingsDraft && settingsDraft.screen_media) || {};
    const mainMeta = textMeta(sys.tpl);
    const itemMeta = sys.itemTpl ? textMeta(sys.itemTpl) : null;
    const rawTpl = (texts[sys.tpl] || "").trim() || (mainMeta && mainMeta.base) || "";
    const rawItem = itemMeta ? ((texts[sys.itemTpl] || "").trim() || itemMeta.base || "") : "";
    const brand = (view && view.brand) || "Мой VPN";
    const tariffs = (view && view.tariffs && view.tariffs.length) ? view.tariffs : ["Стандарт", "Про"];

    let extraVars = {
      brand,
      name: "Основная",
      state: "✅ Всё работает",
      term: "до 12 янв 2027 · осталось 30 дней",
      until: "12 янв 2027",
      days: "30 дней",
      traffic: "12,4 ГБ, безлимит",
      used: "12,4 ГБ",
      limit: "безлимит",
      left: "безлимит",
      pools: "",
      reset: "1 фев",
      devices: "2 из 5",
      link: "https://sub.example/demo-token",
    };
    let rows = [];
    const backRow = [sysButton("back", texts.back || "Назад", { do: "menu" })];

    if (sys.key === "sub") {
      rows = [];
      if (settingsDraft && settingsDraft.subs_in_sub) {
        rows.push([sysButton("subitem", "Основная ✓"), sysButton("subitem", "Запасная")]);
      }
      rows.push(
        [sysButton("traffic", texts.buyTraffic || "Докупить трафик", { do: "traffic" })],
        [sysButton("newlink", "Новая ссылка", { do: "newlink" })],
        [sysButton("remove", texts.removeSub || "Убрать из бота", { do: "remove" })],
        backRow,
      );
    } else if (sys.key === "subs") {
      const sampleSubs = [
        { n: "1", name: "Основная", state: texts.stateActive || "✅ Всё работает", term: "до 12 янв 2027 · осталось 30 дней", until: "12 янв 2027", days: "30 дней", traffic: "12,4 ГБ, безлимит", mark: " ✓" },
        { n: "2", name: "Запасная", state: texts.stateExpired || "⛔️ Подписка закончилась", term: "до 1 дек 2026 · осталось 0 дней", until: "1 дек 2026", days: "0 дней", traffic: "4,1 ГБ, безлимит", mark: "" },
      ];
      const sep = rawItem.includes("\n") ? "\n\n" : "\n";
      extraVars = {
        ...extraVars,
        title: texts.switchTitle || "Какую подписку показать?",
        count: "2",
        current: "Основная",
        first_name: "Анна",
        list: sampleSubs.map((s) => fillPlainVars(rawItem, s)).join(sep),
      };
      rows = [
        [sysButton("subitem", "Основная ✓")],
        [sysButton("subitem", "Запасная")],
        backRow,
      ];
    } else if (sys.key === "connect") {
      rows = [
        [sysButton("copy", "Скопировать ссылку", { do: "copy" })],
        [sysButton("qr", "QR-код", { do: "qr" })],
        [sysButton("app", texts.openPage || "Страница подписки", { do: "app" })],
        backRow,
      ];
    } else if (sys.key === "devices") {
      const sampleDevs = [
        { n: "1", name: "iPhone 16 Pro", info: "iOS 18 · Happ · 8,2 ГБ · 5 мин назад", model: "iPhone 16 Pro", os: "iOS 18", app: "Happ", traffic: "8,2 ГБ", seen: "5 мин назад" },
        { n: "2", name: "MacBook Air", info: "macOS 15 · Kabosu · 4,2 ГБ · 1 ч назад", model: "MacBook Air", os: "macOS 15", app: "Kabosu", traffic: "4,2 ГБ", seen: "1 ч назад" },
      ];
      const sep = rawItem.includes("\n") ? "\n\n" : "\n";
      extraVars = {
        ...extraVars,
        title: texts.devicesTitle || "Устройства",
        wait: "",
        note: texts.devicesNote || "Отвяжи устройство, которым не пользуешься, — место освободится.",
        list: sampleDevs.map((d) => fillPlainVars(rawItem, d)).join(sep),
      };
      rows = [
        [sysButton("device", "❌ iPhone 16 Pro")],
        [sysButton("device", "❌ MacBook Air")],
        backRow,
      ];
    } else if (sys.key === "shop") {
      const sampleTariffs = [
        { tariff: tariffs[0] || "Стандарт", terms: "30 дн. – 365 дн.", limits: "безлимит · устройств: 3", traffic: "без лимита", devices: "3", speed: "", price: "от 199 ₽", description: "Быстрый доступ для телефона и ПК" },
        { tariff: tariffs[1] || "Про", terms: "30 дн. – 365 дн.", limits: "безлимит · устройств: 5", traffic: "без лимита", devices: "5", speed: "", price: "от 349 ₽", description: "Для всей семьи и телевизора" },
      ];
      const sep = rawItem.includes("\n") ? "\n\n" : "\n";
      extraVars = {
        ...extraVars,
        title: (texts.buyTitle || "Выберите тариф"),
        tariffs: sampleTariffs.map((t) => fillPlainVars(rawItem, t)).join(sep),
      };
      rows = [
        [sysButton("tariff", sampleTariffs[0].tariff + " · от 199 ₽", { do: "tariff" })],
        [sysButton("tariff", sampleTariffs[1].tariff + " · от 349 ₽", { do: "tariff" })],
        [sysButton("support", texts.support || "Поддержка", { do: "support" })],
        backRow,
      ];
    } else if (sys.key === "tariff") {
      extraVars = {
        ...extraVars,
        tariff: tariffs[0] || "Стандарт",
        about: "30 дн. · безлимит · устройств: 3",
        term: "30 дн.",
        limits: "безлимит · устройств: 3",
        traffic: "без лимита",
        devices: "3",
        speed: "",
        price: "199 ₽",
        description: "Быстрый доступ для телефона и ПК",
        question: texts.pickTerm || "На какой срок?",
      };
      rows = [
        [sysButton("term", "1 месяц · 199 ₽")],
        [sysButton("term", "3 месяца · 499 ₽")],
        backRow,
      ];
    } else if (sys.key === "traffic") {
      const samplePkgs = [
        { package: "+50 ГБ", about: "50 ГБ на основной трафик", size: "50 ГБ", pool: "основной трафик", price: "99 ₽" },
        { package: "+200 ГБ", about: "200 ГБ на основной трафик", size: "200 ГБ", pool: "основной трафик", price: "249 ₽" },
      ];
      const sep = rawItem.includes("\n") ? "\n\n" : "\n";
      extraVars = {
        ...extraVars,
        title: "Трафик для подписки «Основная»",
        packages: samplePkgs.map((p) => fillPlainVars(rawItem, p)).join(sep),
      };
      rows = [
        [sysButton("package", "+50 ГБ · 99 ₽")],
        [sysButton("package", "+200 ГБ · 249 ₽")],
        backRow,
      ];
    }

    const rendered = applyLineDrop(rawTpl, extraVars);
    const med = mediaMap[sys.key];
    return {
      text: rendered,
      extraVars,
      rows,
      media: med && med.kind && med.source ? med : null,
    };
  }

  function popPreviewHistory() {
    const prev = previewHistory.pop();
    if (!prev) return;
    if (prev.kind === "system" && SYS_SCREENS.some((x) => x.key === prev.id)) {
      selectedKind = "system";
      selectedId = prev.id;
      renderSidebar();
      renderEditor();
    } else if (prev.kind === "custom" && (draft.screens || []).some((x) => x.id === prev.id)) {
      selectedKind = "custom";
      selectedId = prev.id;
      renderSidebar();
      renderEditor();
    }
  }

  function syncPreview() {
    if (!draft) return;

    if (selectedKind === "system") {
      const sys = SYS_SCREENS.find((x) => x.key === selectedId) || SYS_SCREENS[0];
      const pv = buildSystemPreview(sys);
      setLivePreview({
        subtitle: "Системный экран · " + sys.name,
        tip: "Кнопки на этом экране создаёт панель Mikan. Текст и медиа обновляются в реальном времени.",
        text: pv.text,
        rows: pv.rows,
        media: pv.media,
        sim: { status: "", tariff: "", sample: true },
        extraVars: pv.extraVars,
        onBack: previewHistory.length ? popPreviewHistory : null,
        onSystemAction: (action, dryRun) => {
          if (action === "menu") {
            if (dryRun) return previewHistory.length > 0 || (draft.screens || []).length > 0;
            if (previewHistory.length) {
              popPreviewHistory();
            } else if ((draft.screens || []).length) {
              selectedKind = "custom";
              selectedId = draft.main || draft.screens[0].id;
              renderSidebar();
              renderEditor();
            }
            return true;
          }
          if (action === "tariff") {
            if (dryRun) return true;
            previewHistory.push({ kind: "system", id: sys.key });
            selectedKind = "system";
            selectedId = "tariff";
            renderSidebar();
            renderEditor();
            return true;
          }
          const targetSys = ACTION_TO_SYS[action];
          if (targetSys && targetSys !== sys.key) {
            if (dryRun) return true;
            previewHistory.push({ kind: "system", id: sys.key });
            selectedKind = "system";
            selectedId = targetSys;
            renderSidebar();
            renderEditor();
            return true;
          }
          return false;
        },
      });
      return;
    }

    const screens = draft.screens || [];
    let sc = screens.find((s) => s.id === selectedId) || screens.find((s) => s.id === draft.main) || screens[0];
    const fallbackStarter = !sc && view && view.starter_menu && view.starter_menu.screens ? view.starter_menu.screens[0] : null;
    if (!sc && !fallbackStarter) {
      setLivePreview({ subtitle: "С примером данных", text: "", rows: [], sim });
      return;
    }
    const shown = sc || fallbackStarter;
    const isRoot = shown.id === draft.main || shown.id === draft.expired || shown.id === draft.welcome;

    const statusSel = el("select", { title: "Симулятор статуса подписчика" });
    for (const [v, t] of [["", "Все кнопки"], ["none", "Без подписки"], ["active", "Активная"], ["expired", "Истёкшая"]]) {
      statusSel.append(el("option", { value: v, text: t }));
    }
    statusSel.value = sim.status;
    statusSel.onchange = () => { sim.status = statusSel.value; syncPreview(); };

    const tariffSel = el("select", { title: "Симулятор тарифа" }, el("option", { value: "", text: "Любой тариф" }));
    for (const t of (view && view.tariffs) || []) tariffSel.append(el("option", { value: t, text: t }));
    tariffSel.value = sim.tariff;
    tariffSel.onchange = () => { sim.tariff = tariffSel.value; syncPreview(); };

    const sampleCb = el("input", { type: "checkbox" });
    sampleCb.checked = sim.sample;
    sampleCb.onchange = () => { sim.sample = sampleCb.checked; syncPreview(); };

    const extraRows = [];
    if (shown.back && !isRoot) {
      const lastPrev = previewHistory[previewHistory.length - 1];
      extraRows.push([{ label: "⬅️ Назад", do: "screen", to: (lastPrev && lastPrev.kind === "custom" ? lastPrev.id : draft.main) || "" }]);
    }

    setLivePreview({
      subtitle: (sc ? (shown.name || shown.id) : "Стандартное меню Mikan") + " · с примером данных",
      tip: sc ? "Нажимайте на кнопки в превью — откроются разделы и системные экраны." : "Нажмите «Загрузить стандартное меню Mikan», чтобы отредактировать этот шаблон.",
      text: shown.text,
      rows: shown.rows,
      media: attachment(shown),
      sim,
      simControls: [statusSel, tariffSel, el("label", { class: "switch small" }, sampleCb, el("span", { text: "Пример" }))],
      extraRows,
      onBack: previewHistory.length ? popPreviewHistory : null,
      onNavigate: sc ? (targetId) => {
        if (screens.some((x) => x.id === targetId)) {
          previewHistory.push({ kind: "custom", id: sc.id });
          selectedKind = "custom";
          selectedId = targetId;
          renderSidebar();
          renderEditor();
        }
      } : null,
      onSystemAction: sc ? (action, dryRun) => {
        const targetSys = ACTION_TO_SYS[action];
        if (!targetSys) return false;
        if (dryRun) return true;
        previewHistory.push({ kind: "custom", id: sc.id });
        selectedKind = "system";
        selectedId = targetSys;
        renderSidebar();
        renderEditor();
        return true;
      } : null,
    });
  }

  function renderSystemEditor(wrap) {
    const sys = SYS_SCREENS.find((x) => x.key === selectedId);
    if (!sys || !settingsDraft) {
      wrap.hidden = true;
      syncPreview();
      return;
    }
    wrap.hidden = false;
    settingsDraft.texts = settingsDraft.texts || {};
    settingsDraft.screen_media = settingsDraft.screen_media || {};

    const mainMeta = textMeta(sys.tpl) || { vars: "", hint: "", base: "" };
    const itemMeta = sys.itemTpl ? (textMeta(sys.itemTpl) || { vars: "", hint: "", base: "" }) : null;

    const mediaHolder = {};
    if (settingsDraft.screen_media[sys.key]) {
      mediaHolder.media = clone(settingsDraft.screen_media[sys.key]);
    }

    const ta = el("textarea", {
      rows: "7",
      spellcheck: "false",
      placeholder: mainMeta.base || "Пусто — стандартный экран Mikan",
    });
    ta.value = settingsDraft.texts[sys.tpl] || "";
    const counter = el("small", { class: "muted" });

    const resetBtn = el("button", { type: "button", class: "btn small", text: "Сбросить экран" });
    const updateResetState = () => {
      const hasCustom = Boolean(
        (settingsDraft.texts[sys.tpl] || "").trim() ||
        (sys.itemTpl && (settingsDraft.texts[sys.itemTpl] || "").trim()) ||
        settingsDraft.screen_media[sys.key],
      );
      resetBtn.disabled = !hasCustom;
    };

    const drawMeta = () => {
      const hasMed = Boolean(mediaHolder.media && mediaHolder.media.kind);
      const max = hasMed ? 1000 : 3000;
      const len = (ta.value || "").length;
      counter.textContent = len + " / " + max;
      counter.style.color = len > max ? "var(--bad)" : "";
      updateResetState();
      renderSystemList();
      syncPreview();
    };

    const setMainText = (val) => {
      ta.value = val;
      if (val.trim()) settingsDraft.texts[sys.tpl] = val;
      else delete settingsDraft.texts[sys.tpl];
      drawMeta();
      onChange();
    };
    ta.oninput = () => setMainText(ta.value);

    const baseBtn = mainMeta.base ? el("button", {
      type: "button", class: "btn small", text: "Взять шаблон Mikan",
      onclick: () => setMainText(mainMeta.base),
    }) : null;

    resetBtn.onclick = () => {
      delete settingsDraft.texts[sys.tpl];
      if (sys.itemTpl) delete settingsDraft.texts[sys.itemTpl];
      delete settingsDraft.screen_media[sys.key];
      renderEditor();
      onChange();
    };

    const syncMedia = () => {
      if (mediaHolder.media && mediaHolder.media.kind) {
        settingsDraft.screen_media[sys.key] = { kind: mediaHolder.media.kind, source: (mediaHolder.media.source || "").trim() };
      } else {
        delete settingsDraft.screen_media[sys.key];
      }
      drawMeta();
      onChange();
    };

    let itemBlock = null;
    if (sys.itemTpl && itemMeta) {
      const itemTa = el("textarea", {
        rows: "3",
        spellcheck: "false",
        placeholder: itemMeta.base || "Пусто — стандартный вид пункта Mikan",
      });
      itemTa.value = settingsDraft.texts[sys.itemTpl] || "";
      const setItemText = (val) => {
        itemTa.value = val;
        if (val.trim()) settingsDraft.texts[sys.itemTpl] = val;
        else delete settingsDraft.texts[sys.itemTpl];
        drawMeta();
        onChange();
      };
      itemTa.oninput = () => setItemText(itemTa.value);

      itemBlock = el("div", { class: "subcard stack" },
        el("div", { class: "row between wrap" },
          el("label", { text: sys.itemTitle || "Вид одного пункта списка" }),
          el("div", { class: "row" },
            itemMeta.base ? el("button", { type: "button", class: "btn tiny", text: "Шаблон Mikan", onclick: () => setItemText(itemMeta.base) }) : null,
            el("button", { type: "button", class: "btn tiny", text: "Сбросить", onclick: () => setItemText("") }))),
        markdownToolbar(itemTa, parseVarKeys(itemMeta.vars), () => setItemText(itemTa.value)),
        itemTa,
        itemMeta.hint ? el("small", { class: "muted", text: itemMeta.hint }) : null);
    }

    let mergeBlock = null;
    if (sys.key === "sub") {
      const mergeCb = el("input", { type: "checkbox" });
      mergeCb.checked = !!settingsDraft.subs_in_sub;
      mergeCb.onchange = () => {
        settingsDraft.subs_in_sub = mergeCb.checked;
        drawMeta();
        onChange();
      };
      mergeBlock = el("div", { class: "subcard stack" },
        el("label", { class: "switch" }, mergeCb, el("span", { text: "Объединить с «Мои подписки» (переключение подписок прямо здесь)" })),
        el("small", { class: "muted", text: "Если у пользователя несколько подписок, кнопки переключения появятся прямо в этом экране, а отдельная кнопка «Мои подписки (N)» в главном меню скроется." }));
    }

    drawMeta();

    wrap.append(el("div", { class: "card" },
      el("div", { class: "row between wrap" },
        el("div", { class: "row wrap" },
          el("h3", { text: sys.name }),
          el("span", { class: "badge", text: "системный экран" })),
        el("div", { class: "row wrap" }, baseBtn, resetBtn)),
      el("div", { class: "stack gap-top" },
        mergeBlock,
        el("div", { class: "field" },
          el("div", { class: "row between" }, el("label", { text: "Текст экрана (пусто — стандартный Mikan)" }), counter),
          markdownToolbar(ta, parseVarKeys(mainMeta.vars), () => setMainText(ta.value)),
          ta,
          mainMeta.hint ? el("small", { class: "muted", text: mainMeta.hint }) : null),
        itemBlock,
        mediaEditor(mediaHolder, syncMedia),
        el("div", { class: "subcard row between wrap" },
          el("small", { class: "muted", text: sys.buttonsNote }),
          el("button", { type: "button", class: "btn tiny", text: "Иконки кнопок", onclick: onOpenLook })))));
  }

  function renderEditor() {
    const wrap = $("screen-editor");
    wrap.replaceChildren();
    if (selectedKind === "system") {
      renderSystemEditor(wrap);
      return;
    }

    const screens = (draft && draft.screens) || [];
    const idx = screens.findIndex((s) => s.id === selectedId);
    if (idx < 0) {
      wrap.hidden = true;
      syncPreview();
      return;
    }
    wrap.hidden = false;
    const sc = screens[idx];
    sc.rows = sc.rows || [];
    const isRoot = sc.id === draft.main || sc.id === draft.expired || sc.id === draft.welcome;

    const nameIn = el("input", { type: "text", maxlength: "60", value: sc.name || "", placeholder: "Название раздела (видно только вам)" });
    const backCb = el("input", { type: "checkbox" });
    backCb.checked = !!sc.back;
    backCb.disabled = isRoot;

    const ta = el("textarea", { rows: "7", spellcheck: "false", placeholder: "Текст экрана (поддерживается Markdown и переменные)…" });
    ta.value = sc.text || "";
    const counter = el("small", { class: "muted" });

    const drawPreview = () => {
      const med = attachment(sc);
      const max = med ? 1000 : 3500;
      const len = (sc.text || "").length;
      counter.textContent = len + " / " + max;
      counter.style.color = len > max ? "var(--bad)" : "";
      syncPreview();
    };

    const titleEl = el("h3", { text: sc.name || sc.id });
    const edited = () => { drawPreview(); renderSidebar(); renderRoots(); onChange(); };
    nameIn.oninput = () => { sc.name = nameIn.value; titleEl.textContent = sc.name || sc.id; renderSidebar(); renderRoots(); syncPreview(); onChange(); };
    backCb.onchange = () => { sc.back = backCb.checked; edited(); };
    ta.oninput = () => { sc.text = ta.value; drawPreview(); onChange(); };

    const delBtn = el("button", {
      type: "button", class: "btn small danger", text: "Удалить раздел",
      onclick: () => ask(delBtn, "Удалить раздел «" + (sc.name || sc.id) + "»?", () => {
        screens.splice(idx, 1);
        if (draft.main === sc.id) draft.main = screens[0]?.id || "";
        if (draft.expired === sc.id) draft.expired = "";
        if (draft.welcome === sc.id) draft.welcome = "";
        selectedId = screens[0]?.id || "";
        renderRoots();
        renderSidebar();
        renderEditor();
        onChange();
      }, "Удалить"),
    });

    const varKeys = ["first_name", "brand", "name", "state", "term", "until", "days", "traffic", "devices", "link", "tg_id"];
    drawPreview();

    wrap.append(el("div", { class: "card" },
      el("div", { class: "row between wrap" },
        el("div", { class: "row" }, titleEl, el("code", { text: "id: " + sc.id })),
        delBtn),
      el("div", { class: "stack gap-top" },
        el("div", { class: "row between wrap" },
          el("div", { class: "field", style: "flex:1;min-width:220px" }, el("label", { text: "Название раздела" }), nameIn),
          el("label", { class: "switch", style: "margin-top:16px" }, backCb, el("span", { text: isRoot ? "Корневой экран (без «Назад»)" : "Кнопка «Назад» внизу" }))),
        el("div", { class: "field" },
          el("div", { class: "row between" }, el("label", { text: "Текст раздела" }), counter),
          markdownToolbar(ta, varKeys, () => { sc.text = ta.value; drawPreview(); onChange(); }),
          ta),
        mediaEditor(sc, edited),
        el("div", { class: "field" }, el("label", { text: "Кнопки раздела" }), rowsEditor(sc.rows, edited)))));
  }

  function openSystemScreen(key = "sub") {
    selectedKind = "system";
    selectedId = SYS_SCREENS.some((x) => x.key === key) ? key : "sub";
    previewHistory = [];
    renderSidebar();
    renderEditor();
  }

  function init(cb, openLookCb) {
    onChange = cb;
    if (openLookCb) onOpenLook = openLookCb;
    $("menu-on").onchange = () => { draft.on = $("menu-on").checked; onChange(); };
    $("menu-main").onchange = () => { draft.main = $("menu-main").value; renderSidebar(); renderEditor(); onChange(); };
    $("menu-expired").onchange = () => { draft.expired = $("menu-expired").value; renderSidebar(); renderEditor(); onChange(); };
    $("menu-welcome").onchange = () => { draft.welcome = $("menu-welcome").value; renderSidebar(); renderEditor(); onChange(); };

    const addScreen = () => {
      const id = newID();
      draft.screens.push({ id, name: "Новый раздел", text: "", rows: [], back: true });
      if (!draft.main) draft.main = id;
      selectedKind = "custom";
      selectedId = id;
      renderRoots();
      renderSidebar();
      renderEditor();
      onChange();
    };
    $("screen-add").onclick = addScreen;
    $("menu-empty-add").onclick = addScreen;

    const loadStarter = () => {
      const apply = () => {
        draft = clone(view.starter_menu);
        selectedKind = "custom";
        selectedId = draft.main || (draft.screens[0]?.id || "");
        previewHistory = [];
        renderRoots();
        renderSidebar();
        renderEditor();
        onChange();
      };
      if ((draft.screens || []).length) {
        ask($("menu-starter"), "Заменить текущие разделы стандартным меню Mikan?", apply, "Заменить");
      } else {
        apply();
      }
    };
    $("menu-starter").onclick = loadStarter;
    $("menu-empty-starter").onclick = loadStarter;
  }

  function bindSettings(s) {
    settingsDraft = s;
    if (draft) {
      renderSystemList();
      if (selectedKind === "system") renderEditor();
      else syncPreview();
    }
  }

  function applyView(v, force) {
    view = v;
    const raw = clone(v.menu || {});
    const incoming = {
      on: !!raw.on,
      main: raw.main || "",
      expired: raw.expired || "",
      welcome: raw.welcome || "",
      screens: Array.isArray(raw.screens) ? raw.screens : [],
    };
    const serverChanged = !saved || comparable(incoming) !== comparable(saved);
    if (force || !saved || (serverChanged && !dirty())) {
      saved = clone(incoming);
      draft = clone(incoming);
      renderRoots();
      renderSidebar();
      renderEditor();
    } else {
      saved = clone(incoming);
    }
  }

  function revert() {
    if (!saved) return;
    draft = clone(saved);
    renderRoots();
    renderSidebar();
    renderEditor();
  }

  return { init, applyView, bindSettings, openSystemScreen, dirty, getDraft, revert, syncPreview };
})();
