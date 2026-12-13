// Tab 1: Unified Menu & System Screens Constructor with Live Interactive Telegram Preview.
"use strict";

window.MenuTab = (() => {
  const { $, el, clone, newID, ask, attachment, STYLE_NAMES, emojiInput, mediaEditor, markdownToolbar, rowsEditor, setLivePreview } = K;

  // System screens rendered by Mikan (templates live in settings.texts, media in settings.screen_media).
  const SYS_SCREENS = [
    {
      key: "sub",
      name: "Подписка",
      short: "Статус, срок, трафик, новая ссылка",
      tpl: "sub.screen",
      buttonsNote: "Настройте подписи, TG Premium эмодзи и цвета системных кнопок этого экрана прямо здесь.",
      buttons: [
        { iconKey: "traffic", textKey: "buyTraffic", name: "Докупить трафик" },
        { iconKey: "buy_device", textKey: "buyDevice", name: "Докупить устройство" },
        { iconKey: "newlink", name: "Новая ссылка" },
        { iconKey: "remove", textKey: "removeSub", name: "Убрать из бота" },
        { iconKey: "subitem", name: "Подписка в списке (переключатель)" },
        { iconKey: "back", textKey: "back", name: "Назад" },
      ],
    },
    {
      key: "subs",
      name: "Мои подписки",
      short: "Переключение, если подписок несколько",
      tpl: "subs.screen",
      itemTpl: "subs.item",
      itemTitle: "Как выглядит одна подписка в списке",
      buttonsNote: "Настройте иконки и цвета кнопок переключения подписок и «Назад».",
      buttons: [
        { iconKey: "subitem", name: "Подписка в списке" },
        { iconKey: "back", textKey: "back", name: "Назад" },
      ],
    },
    {
      key: "connect",
      name: "Подключить устройство",
      short: "Инструкция, копирование ссылки и QR",
      tpl: "connect.screen",
      buttonsNote: "Настройте TG Premium эмодзи, цвета и надписи кнопок экрана подключения.",
      buttons: [
        { iconKey: "copy", name: "Скопировать ссылку" },
        { iconKey: "qr", name: "QR-код" },
        { iconKey: "app", textKey: "openPage", name: "Открыть страницу подписки" },
        { iconKey: "back", textKey: "back", name: "Назад" },
      ],
    },
    {
      key: "devices",
      name: "Устройства",
      short: "Список привязанных устройств и отвязка",
      tpl: "devices.screen",
      itemTpl: "devices.item",
      itemTitle: "Как выглядит одно устройство в списке",
      buttonsNote: "Настройте кнопки отвязки, «Докупить устройство» и «Назад».",
      buttons: [
        { iconKey: "device", name: "Устройство в списке (отвязка)" },
        { iconKey: "buy_device", textKey: "buyDevice", name: "Докупить устройство" },
        { iconKey: "back", textKey: "back", name: "Назад" },
      ],
    },
    {
      key: "shop",
      name: "Покупка и продление",
      short: "Список тарифов для покупки и продления",
      tpl: "shop.list",
      itemTpl: "shop.item",
      itemTitle: "Как выглядит один тариф в списке",
      buttonsNote: "Настройте кнопки тарифов, «Поддержка» и «Назад».",
      buttons: [
        { iconKey: "tariff", name: "Тариф в списке" },
        { iconKey: "support", textKey: "support", name: "Поддержка" },
        { iconKey: "back", textKey: "back", name: "Назад" },
      ],
    },
    {
      key: "tariff",
      name: "Выбранный тариф",
      short: "Выбор срока и способа оплаты тарифа",
      tpl: "shop.tariff",
      buttonsNote: "Настройте кнопки сроков и каждого способа оплаты (свой текст, TG Premium иконка и цвет).",
      buttons: [
        { iconKey: "term", name: "Срок тарифа" },
        { iconKey: "pay_card", textKey: "payCard", name: "Оплата картой / СБП (%s — цена)" },
        { iconKey: "pay_stars", textKey: "payStars", name: "Оплата Telegram Stars (%s — цена)" },
        { iconKey: "pay_crypto", textKey: "payCrypto", name: "Оплата криптой (%s — цена)" },
        { iconKey: "pay", name: "Другой способ оплаты (общий стиль)" },
        { iconKey: "payurl", textKey: "payButton", name: "Кнопка «Оплатить» в счёте (%s — сумма)" },
        { iconKey: "back", textKey: "back", name: "Назад" },
      ],
    },
    {
      key: "traffic",
      name: "Пакеты трафика",
      short: "Меню докупки дополнительных ГБ",
      tpl: "traffic.screen",
      itemTpl: "traffic.item",
      itemTitle: "Как выглядит один пакет трафика",
      buttonsNote: "Настройте кнопки пакетов трафика, оплаты и «Назад».",
      buttons: [
        { iconKey: "package", name: "Пакет трафика" },
        { iconKey: "pay_card", textKey: "payCard", name: "Оплата картой / СБП (%s — цена)" },
        { iconKey: "pay_stars", textKey: "payStars", name: "Оплата Telegram Stars (%s — цена)" },
        { iconKey: "pay", name: "Другой способ оплаты (общий стиль)" },
        { iconKey: "back", textKey: "back", name: "Назад" },
      ],
    },
    {
      key: "device",
      name: "Докупка устройства",
      short: "Покупка доп. слота устройства",
      tpl: "device.screen",
      buttonsNote: "Настройте саму кнопку «Докупить устройство» (текст, TG Premium иконка, цвет и где показывать), кнопки оплаты и все фразы этого экрана.",
      buttons: [
        { iconKey: "buy_device", textKey: "buyDevice", name: "Кнопка «Докупить устройство» (на Подписке и Устройствах)" },
        { iconKey: "pay_card", textKey: "payCard", name: "Оплата картой / СБП (%s — цена)" },
        { iconKey: "pay_stars", textKey: "payStars", name: "Оплата Telegram Stars (%s — цена)" },
        { iconKey: "pay_crypto", textKey: "payCrypto", name: "Оплата криптой (%s — цена)" },
        { iconKey: "pay", name: "Другой способ оплаты (общий стиль)" },
        { iconKey: "payurl", textKey: "payButton", name: "Кнопка «Оплатить» в счёте (%s — сумма)" },
        { iconKey: "back", textKey: "back", name: "Назад" },
      ],
      phrases: ["deviceTitle", "deviceNow", "deviceKeep", "deviceUntil", "deviceLeft", "deviceGone", "payHow", "payDevice", "paidDevice"],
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
    buy_device: "device",
  };

  let view = null;
  let saved = null;
  let savedHash = "";
  let draft = null;
  let settingsDraft = null;
  let selectedKind = "custom"; // "custom" | "system"
  let selectedId = "";
  let editVariant = "one"; // "one" | "many" (active sub-count tab in editor)
  let previewHistory = []; // [{ kind, id }]
  let sim = { status: "", subs: "", tariff: "", sample: true };
  let onChange = () => {};
  let onOpenLook = () => {};
  const MAX_SCREENS = 60;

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
        text_many: s.text_many || "",
        media: s.media || null,
        media_many: s.media_many || null,
        back: !!s.back,
        rows: s.rows || [],
      })),
    });
  }

  function setSaved(m) {
    saved = clone(m);
    savedHash = comparable(saved);
  }

  function dirty() {
    return !!(saved && draft && savedHash !== comparable(draft));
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

    const mergedSubs = Boolean(settingsDraft && settingsDraft.subs_in_sub);
    if (mergedSubs && selectedKind === "system" && selectedId === "subs") {
      selectedId = "sub";
    }

    for (const sys of SYS_SCREENS) {
      if (sys.key === "subs" && mergedSubs) continue;
      const hasMany = sys.key === "sub" && Boolean((texts["sub.screen_many"] || "").trim() || (mediaMap.sub_many && mediaMap.sub_many.kind && mediaMap.sub_many.source));
      const hasText = Boolean((texts[sys.tpl] || "").trim() || (sys.itemTpl && (texts[sys.itemTpl] || "").trim()) || (sys.key === "sub" && (texts["sub.screen_many"] || "").trim()));
      const med = mediaMap[sys.key];
      const hasMedia = Boolean((med && med.kind && med.source) || (sys.key === "sub" && mediaMap.sub_many && mediaMap.sub_many.kind && mediaMap.sub_many.source));
      const isActive = selectedKind === "system" && selectedId === sys.key;

      const badges = [];
      if (hasText) badges.push(el("span", { class: "badge accent", text: "Свой текст" }));
      if (hasMedia) badges.push(el("span", { class: "badge good", text: "Медиа" }));
      if (sys.key === "sub" && mergedSubs) badges.push(el("span", { class: "badge good", text: "+ Подписки" }));
      if (hasMany) badges.push(el("span", { class: "badge accent", text: "1 / 2+" }));

      box.append(el("button", {
        type: "button",
        class: "screen-item" + (isActive ? " active" : ""),
        onclick: () => {
          selectedKind = "system";
          selectedId = sys.key;
          editVariant = "one";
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
        if (attachment(s) || (s.media_many && s.media_many.kind && s.media_many.source)) badges.push(el("span", { class: "badge good", text: "Медиа" }));
        if ((s.text_many && s.text_many.trim()) || (s.media_many && s.media_many.kind && s.media_many.source)) badges.push(el("span", { class: "badge accent", text: "1 / 2+" }));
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
            editVariant = "one";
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
          if (m[1] === "mark") continue;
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
    return applyLineDrop(tpl, vars).replace(/\{([a-z0-9_]+)\}/g, (m, k) => (
      Object.prototype.hasOwnProperty.call(vars, k) && vars[k] != null ? vars[k] : m
    ));
  }

  function sysButton(key, label, extra = {}, fallbackKey = "") {
    const lookOn = !!(settingsDraft && settingsDraft.look && settingsDraft.look.on);
    const icons = (lookOn && settingsDraft.look.icons) || {};
    const ic = icons[key] || {};
    const fb = fallbackKey ? (icons[fallbackKey] || {}) : {};
    return { label, icon: ic.id || fb.id || "", style: ic.style || fb.style || "", ...extra };
  }

  function buildSystemPreview(sys) {
    const texts = (settingsDraft && settingsDraft.texts) || {};
    const mediaMap = (settingsDraft && settingsDraft.screen_media) || {};
    const isSubMany = sys.key === "sub" && editVariant === "many";
    const mainMeta = textMeta(isSubMany ? "sub.screen_many" : sys.tpl) || textMeta(sys.tpl);
    const baseSubMeta = sys.key === "sub" ? textMeta("sub.screen") : mainMeta;
    const itemMeta = sys.itemTpl ? textMeta(sys.itemTpl) : null;
    const rawTpl = isSubMany
      ? ((texts["sub.screen_many"] || "").trim() || (texts["sub.screen"] || "").trim() || (baseSubMeta && baseSubMeta.base) || "")
      : ((texts[sys.tpl] || "").trim() || (mainMeta && mainMeta.base) || "");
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
      pools: "Белые списки 🚀: 1,2 ГБ из 5 ГБ",
      pool_name: "Белые списки 🚀",
      pool_traffic: "1,2 ГБ из 5 ГБ",
      pool_used: "1,2 ГБ",
      pool_limit: "5 ГБ",
      pool_left: "3,8 ГБ",
      reset: "1 фев",
      devices: "2 из 5",
      subs_count: isSubMany ? "3" : "1",
      link: "https://sub.example/demo-token",
    };
    let rows = [];
    const backRow = [sysButton("back", texts.back || "Назад", { do: "menu" })];

    if (sys.key === "sub") {
      rows = [];
      if (isSubMany && settingsDraft && settingsDraft.subs_in_sub) {
        rows.push([sysButton("subitem", "Основная ✓"), sysButton("subitem", "Запасная")]);
      }
      rows.push(
        [sysButton("traffic", texts.buyTraffic || "Докупить трафик", { do: "traffic" })],
        ...(settingsDraft && settingsDraft.hide_buy_device_sub ? [] : [[sysButton("buy_device", texts.buyDevice || "📱 Докупить устройство", { do: "buy_device" })]]),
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
        ...(settingsDraft && settingsDraft.hide_buy_device_devs ? [] : [[sysButton("buy_device", texts.buyDevice || "📱 Докупить устройство", { do: "buy_device" })]]),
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
    } else if (sys.key === "device") {
      extraVars = {
        ...extraVars,
        title: (texts.deviceTitle || "Ещё одно устройство для подписки «%s»").replace("%s", "Основная"),
        now: (texts.deviceNow || "Сейчас устройств: %d, станет %d.").replace("%d", "3").replace("%d", "4"),
        limit: "3",
        next: "4",
        term: texts.deviceKeep || "Устройство останется и при продлении: продление будет дороже на его цену.",
        left: (texts.deviceLeft || "Можно докупить ещё: %d.").replace("%d", "2"),
        left_num: "2",
        price: "99 ₽",
        question: texts.payHow || "Как оплатить?",
      };
      const cardLbl = (texts.payCard || "💳 Картой или СБП — %s").replace("%s", "99 ₽");
      const starsLbl = (texts.payStars || "⭐ Telegram Stars — %s").replace("%s", "⭐ 60");
      rows = [
        [sysButton("pay_card", cardLbl, {}, "pay")],
        [sysButton("pay_stars", starsLbl, {}, "pay")],
        backRow,
      ];
    }

    const rendered = applyLineDrop(rawTpl, extraVars);
    const med = (isSubMany && mediaMap.sub_many && mediaMap.sub_many.kind && mediaMap.sub_many.source)
      ? mediaMap.sub_many
      : mediaMap[sys.key];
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
      let sysSimControls = null;
      if (sys.key === "sub") {
        const subModeSel = el("select", { title: "Симулятор количества подписок" },
          el("option", { value: "one", text: "1 подписка" }),
          el("option", { value: "many", text: "2+ подписок" }));
        subModeSel.value = editVariant;
        subModeSel.onchange = () => { editVariant = subModeSel.value; renderEditor(); };
        sysSimControls = [subModeSel];
      }
      setLivePreview({
        subtitle: "Системный экран · " + sys.name + (sys.key === "sub" ? (editVariant === "many" ? " (2+ подписок)" : " (1 подписка)") : ""),
        tip: "Кнопки на этом экране создаёт панель Mikan. Текст и медиа обновляются в реальном времени.",
        text: pv.text,
        rows: pv.rows,
        media: pv.media,
        sim: { status: "", subs: editVariant, tariff: "", sample: true },
        simControls: sysSimControls,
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
          let targetSys = ACTION_TO_SYS[action];
          if (targetSys === "subs" && settingsDraft && settingsDraft.subs_in_sub) targetSys = "sub";
          if (targetSys && targetSys !== sys.key) {
            if (dryRun) return true;
            previewHistory.push({ kind: "system", id: sys.key });
            selectedKind = "system";
            selectedId = targetSys;
            if (targetSys === "sub") editVariant = sim.subs === "many" ? "many" : "one";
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
    for (const [v, t] of [["", "Все статусы"], ["none", "Без подписки"], ["active", "Активная"], ["expired", "Истёкшая"]]) {
      statusSel.append(el("option", { value: v, text: t }));
    }
    statusSel.value = sim.status;
    statusSel.onchange = () => { sim.status = statusSel.value; syncPreview(); };

    const subsSel = el("select", { title: "Симулятор количества подписок" });
    for (const [v, t] of [["", "Все подписки"], ["one", "1 подписка"], ["many", "2+ подписок"]]) {
      subsSel.append(el("option", { value: v, text: t }));
    }
    subsSel.value = sim.subs || "";
    subsSel.onchange = () => {
      sim.subs = subsSel.value;
      if (sim.subs === "one" || sim.subs === "many") editVariant = sim.subs;
      renderEditor();
    };

    const tariffSel = el("select", { title: "Симулятор тарифа" }, el("option", { value: "", text: "Любой тариф" }));
    for (const t of (view && view.tariffs) || []) tariffSel.append(el("option", { value: t, text: t }));
    tariffSel.value = sim.tariff;
    tariffSel.onchange = () => { sim.tariff = tariffSel.value; syncPreview(); };

    const sampleCb = el("input", { type: "checkbox" });
    sampleCb.checked = sim.sample;
    sampleCb.onchange = () => { sim.sample = sampleCb.checked; syncPreview(); };

    const extraRows = [];
    if (shown.back && !isRoot) {
      extraRows.push([{ label: "⬅️ Назад", do: "preview_back" }]);
    }

    const previewMany = sim.subs === "many" || (sim.subs === "" && editVariant === "many");
    const shownText = (previewMany && shown.text_many && shown.text_many.trim()) ? shown.text_many : shown.text;
    const shownMedia = (previewMany && shown.media_many && shown.media_many.kind && shown.media_many.source) ? shown.media_many : attachment(shown);
    const modeTag = previewMany ? " · 2+ подписок" : (sim.subs === "one" ? " · 1 подписка" : "");

    setLivePreview({
      subtitle: (sc ? (shown.name || shown.id) : "Стандартное меню Mikan") + modeTag + " · с примером данных",
      tip: sc ? "Нажимайте на кнопки в превью — откроются разделы и системные экраны." : "Нажмите «Загрузить стандартное меню Mikan», чтобы отредактировать этот шаблон.",
      text: shownText,
      rows: shown.rows,
      media: shownMedia,
      sim: { ...sim, subs: previewMany ? "many" : sim.subs },
      simControls: [statusSel, subsSel, tariffSel, el("label", { class: "switch small" }, sampleCb, el("span", { text: "Пример" }))],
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
        if (action === "preview_back") {
          const canBack = previewHistory.length > 0 || screens.some((x) => x.id === draft.main && x.id !== sc.id);
          if (dryRun) return canBack;
          if (previewHistory.length) {
            popPreviewHistory();
          } else if (draft.main && screens.some((x) => x.id === draft.main)) {
            selectedKind = "custom";
            selectedId = draft.main;
            renderSidebar();
            renderEditor();
          }
          return true;
        }
        let targetSys = ACTION_TO_SYS[action];
        if (targetSys === "subs" && settingsDraft && settingsDraft.subs_in_sub) targetSys = "sub";
        if (!targetSys) return false;
        if (dryRun) return true;
        previewHistory.push({ kind: "custom", id: sc.id });
        selectedKind = "system";
        selectedId = targetSys;
        if (targetSys === "sub") editVariant = (sim.subs === "many" || editVariant === "many") ? "many" : "one";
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

    const isSub = sys.key === "sub";
    const isMany = isSub && editVariant === "many";
    const activeTplKey = isMany ? "sub.screen_many" : sys.tpl;
    const activeMediaKey = isMany ? "sub_many" : sys.key;

    const mainMeta = textMeta(activeTplKey) || textMeta(sys.tpl) || { vars: "", hint: "", base: "" };
    const itemMeta = sys.itemTpl ? (textMeta(sys.itemTpl) || { vars: "", hint: "", base: "" }) : null;

    const mediaHolder = {};
    if (settingsDraft.screen_media[activeMediaKey]) {
      mediaHolder.media = clone(settingsDraft.screen_media[activeMediaKey]);
    }

    const ta = el("textarea", {
      rows: "7",
      spellcheck: "false",
      placeholder: isMany
        ? "Пусто — используется текст из вкладки «1 подписка»"
        : (mainMeta.base || "Пусто — стандартный экран Mikan"),
    });
    ta.value = settingsDraft.texts[activeTplKey] || "";
    const counter = el("small", { class: "muted" });

    const resetBtn = el("button", { type: "button", class: "btn small", text: "Сбросить экран" });
    const updateResetState = () => {
      const hasCustom = Boolean(
        (settingsDraft.texts[sys.tpl] || "").trim() ||
        (sys.itemTpl && (settingsDraft.texts[sys.itemTpl] || "").trim()) ||
        settingsDraft.screen_media[sys.key] ||
        (isSub && ((settingsDraft.texts["sub.screen_many"] || "").trim() || settingsDraft.screen_media.sub_many)),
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
      if (val.trim()) settingsDraft.texts[activeTplKey] = val;
      else delete settingsDraft.texts[activeTplKey];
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
      if (isSub) {
        delete settingsDraft.texts["sub.screen_many"];
        delete settingsDraft.screen_media.sub_many;
      }
      renderEditor();
      onChange();
    };

    const syncMedia = () => {
      if (mediaHolder.media && mediaHolder.media.kind) {
        settingsDraft.screen_media[activeMediaKey] = { kind: mediaHolder.media.kind, source: (mediaHolder.media.source || "").trim() };
      } else {
        delete settingsDraft.screen_media[activeMediaKey];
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
    let variantBar = null;
    if (isSub) {
      const mergeCb = el("input", { type: "checkbox" });
      mergeCb.checked = !!settingsDraft.subs_in_sub;
      mergeCb.onchange = () => {
        settingsDraft.subs_in_sub = mergeCb.checked;
        renderSystemList();
        syncPreview();
        onChange();
      };
      mergeBlock = el("div", { class: "subcard stack" },
        el("label", { class: "switch" }, mergeCb, el("span", { text: "Объединить с «Мои подписки» (переключение подписок прямо здесь)" })),
        el("small", { class: "muted", text: "Когда у человека 2+ подписок, кнопки переключения появятся прямо здесь, а лишний раздел «Мои подписки» скроется." }));

      const hasManyOverride = Boolean((settingsDraft.texts["sub.screen_many"] || "").trim() || (settingsDraft.screen_media.sub_many && settingsDraft.screen_media.sub_many.kind));
      variantBar = el("div", { class: "row between wrap" },
        el("div", { class: "subtabs" },
          el("button", {
            type: "button",
            class: "subtab" + (editVariant === "one" ? " active" : ""),
            text: "1 подписка",
            onclick: () => { editVariant = "one"; renderEditor(); },
          }),
          el("button", {
            type: "button",
            class: "subtab" + (editVariant === "many" ? " active" : ""),
            text: "2+ подписок" + (hasManyOverride ? " •" : ""),
            onclick: () => { editVariant = "many"; renderEditor(); },
          })),
        el("small", { class: "muted", text: isMany ? "Пустые поля берут текст и медиа из «1 подписка»." : "Основной вид экрана." }));
    }

    let deviceVisBlock = null;
    if (sys.key === "device") {
      const subCb = el("input", { type: "checkbox" });
      subCb.checked = !settingsDraft.hide_buy_device_sub;
      subCb.onchange = () => {
        settingsDraft.hide_buy_device_sub = !subCb.checked;
        syncPreview();
        onChange();
      };
      const devsCb = el("input", { type: "checkbox" });
      devsCb.checked = !settingsDraft.hide_buy_device_devs;
      devsCb.onchange = () => {
        settingsDraft.hide_buy_device_devs = !devsCb.checked;
        syncPreview();
        onChange();
      };
      deviceVisBlock = el("div", { class: "subcard stack" },
        el("b", { class: "small", text: "Где автоматически показывать кнопку «Докупить устройство»" }),
        el("label", { class: "switch" }, subCb, el("span", { text: "На системном экране «Подписка»" })),
        el("label", { class: "switch" }, devsCb, el("span", { text: "На системном экране «Устройства»" })),
        el("small", { class: "muted", text: "Кнопку также можно добавить вручную в любой свой раздел меню (действие «Докупить устройство»)." }));
    }

    let buttonsBlock = null;
    if (sys.buttons && sys.buttons.length) {
      settingsDraft.look = settingsDraft.look || { on: false, strip_emoji: true, emoji: {}, icons: {}, library: [] };
      settingsDraft.look.icons = settingsDraft.look.icons || {};
      const rowsBox = el("div", { class: "icons-grid" });
      const styles = (view && view.styles) || ["", "primary", "success", "danger"];

      for (const spec of sys.buttons) {
        const curIc = settingsDraft.look.icons[spec.iconKey] || { id: "", style: "" };
        const swatch = el("span", { class: "swatch " + (curIc.style || "") });
        const styleSel = el("select", { title: "Цвет кнопки" });
        for (const s of styles) {
          styleSel.append(el("option", { value: s, text: STYLE_NAMES[s] || s }));
        }
        styleSel.value = curIc.style || "";

        const updateIcon = (idVal, styleVal) => {
          swatch.className = "swatch " + (styleVal || "");
          if (idVal || styleVal) {
            settingsDraft.look.icons[spec.iconKey] = { id: idVal, style: styleVal };
            if (!settingsDraft.look.on) settingsDraft.look.on = true;
          } else {
            delete settingsDraft.look.icons[spec.iconKey];
          }
          syncPreview();
          onChange();
        };
        const iconWrap = emojiInput(curIc.id || "", (val) => updateIcon(val, styleSel.value), "TG Premium эмодзи (ID)");
        styleSel.onchange = () => updateIcon((settingsDraft.look.icons[spec.iconKey]?.id) || "", styleSel.value);

        let textInput = null;
        if (spec.textKey) {
          const meta = textMeta(spec.textKey);
          textInput = el("input", {
            type: "text",
            spellcheck: "false",
            placeholder: (meta && meta.default) || spec.name,
            value: settingsDraft.texts[spec.textKey] || "",
          });
          textInput.oninput = () => {
            if (textInput.value.trim()) settingsDraft.texts[spec.textKey] = textInput.value;
            else delete settingsDraft.texts[spec.textKey];
            syncPreview();
            onChange();
          };
        }

        rowsBox.append(el("div", { class: "sys-btn-row" },
          el("div", { class: "row between wrap" },
            el("b", { class: "small", text: spec.name }),
            spec.iconKey === "buy_device" ? el("span", { class: "badge accent", text: "кнопка входа" }) : null),
          textInput,
          el("div", { class: "sys-btn-controls" }, iconWrap, el("div", { class: "row" }, swatch, styleSel))));
      }

      buttonsBlock = el("div", { class: "subcard stack" },
        el("div", { class: "row between wrap" },
          el("b", { text: "Кнопки экрана: текст, TG Premium эмодзи и цвет" }),
          el("button", { type: "button", class: "btn tiny", text: "Все системные иконки", onclick: onOpenLook })),
        el("small", { class: "muted", text: sys.buttonsNote }),
        rowsBox);
    }

    let phrasesBlock = null;
    if (sys.phrases && sys.phrases.length) {
      const phraseItems = sys.phrases.map((k) => textMeta(k)).filter(Boolean);
      if (phraseItems.length) {
        const list = el("div", { class: "stack gap-top-sm" });
        for (const t of phraseItems) {
          const inp = el("input", {
            type: "text",
            spellcheck: "false",
            placeholder: t.default || "",
            value: settingsDraft.texts[t.key] || "",
          });
          inp.oninput = () => {
            if (inp.value.trim()) settingsDraft.texts[t.key] = inp.value;
            else delete settingsDraft.texts[t.key];
            syncPreview();
            onChange();
          };
          list.append(el("div", { class: "field" }, el("label", { class: "small", text: t.title }), inp));
        }
        phrasesBlock = el("details", { class: "subcard" },
          el("summary", {}, el("b", { text: "Тексты и фразы экрана (" + phraseItems.length + ")" })),
          list);
      }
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
        deviceVisBlock,
        variantBar,
        el("div", { class: "field" },
          el("div", { class: "row between" }, el("label", { text: isMany ? "Текст экрана для 2+ подписок (опционально)" : "Текст экрана (пусто — стандартный Mikan)" }), counter),
          markdownToolbar(ta, parseVarKeys(mainMeta.vars), () => setMainText(ta.value)),
          ta,
          mainMeta.hint ? el("small", { class: "muted", text: mainMeta.hint }) : null),
        itemBlock,
        mediaEditor(mediaHolder, syncMedia),
        buttonsBlock,
        phrasesBlock)));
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
    const supportsMany = sc.id !== draft.welcome;
    if (!supportsMany && editVariant === "many") editVariant = "one";
    const isMany = supportsMany && editVariant === "many";

    const nameIn = el("input", { type: "text", maxlength: "60", value: sc.name || "", placeholder: "Название раздела (видно только вам)" });
    const backCb = el("input", { type: "checkbox" });
    backCb.checked = !!sc.back;
    backCb.disabled = isRoot;

    const mediaHolder = {};
    if (isMany) {
      if (sc.media_many) mediaHolder.media = clone(sc.media_many);
    } else if (attachment(sc)) {
      mediaHolder.media = clone(attachment(sc));
    }

    const ta = el("textarea", {
      rows: "7",
      spellcheck: "false",
      placeholder: isMany
        ? "Пусто — используется основной текст раздела"
        : "Текст экрана (поддерживается Markdown и переменные)…",
    });
    ta.value = isMany ? (sc.text_many || "") : (sc.text || "");
    const counter = el("small", { class: "muted" });

    const drawPreview = () => {
      const med = isMany ? (sc.media_many || attachment(sc)) : attachment(sc);
      const max = med ? 1000 : 3500;
      const len = (ta.value || "").length;
      counter.textContent = len + " / " + max;
      counter.style.color = len > max ? "var(--bad)" : "";
      syncPreview();
    };

    const titleEl = el("h3", { text: sc.name || sc.id });
    const edited = () => { drawPreview(); renderSidebar(); renderRoots(); onChange(); };
    const setText = (val) => {
      ta.value = val;
      if (isMany) {
        if (val.trim()) sc.text_many = val;
        else delete sc.text_many;
      } else {
        sc.text = val;
      }
      drawPreview();
      onChange();
    };
    const syncCustomMedia = () => {
      if (isMany) {
        if (mediaHolder.media && mediaHolder.media.kind) sc.media_many = { kind: mediaHolder.media.kind, source: (mediaHolder.media.source || "").trim() };
        else delete sc.media_many;
      } else {
        delete sc.photo;
        if (mediaHolder.media && mediaHolder.media.kind) sc.media = { kind: mediaHolder.media.kind, source: (mediaHolder.media.source || "").trim() };
        else delete sc.media;
      }
      edited();
    };

    nameIn.oninput = () => { sc.name = nameIn.value; titleEl.textContent = sc.name || sc.id; renderSidebar(); renderRoots(); syncPreview(); onChange(); };
    backCb.onchange = () => { sc.back = backCb.checked; edited(); };
    ta.oninput = () => setText(ta.value);

    const delBtn = el("button", {
      type: "button", class: "btn small danger", text: "Удалить раздел",
      onclick: () => ask(delBtn, "Удалить раздел «" + (sc.name || sc.id) + "»?", () => {
        screens.splice(idx, 1);
        if (draft.main === sc.id) draft.main = screens[0]?.id || "";
        if (draft.expired === sc.id) draft.expired = "";
        if (draft.welcome === sc.id) draft.welcome = "";
        if (!screens.length) {
          draft.on = false;
          $("menu-on").checked = false;
        }
        selectedId = screens[0]?.id || "";
        editVariant = "one";
        renderRoots();
        renderSidebar();
        renderEditor();
        onChange();
      }, "Удалить"),
    });

    let variantBar = null;
    if (supportsMany) {
      const hasManyOverride = Boolean((sc.text_many && sc.text_many.trim()) || (sc.media_many && sc.media_many.kind));
      variantBar = el("div", { class: "row between wrap" },
        el("div", { class: "subtabs" },
          el("button", {
            type: "button",
            class: "subtab" + (editVariant === "one" ? " active" : ""),
            text: "Основной (1 подписка)",
            onclick: () => { editVariant = "one"; sim.subs = "one"; renderEditor(); },
          }),
          el("button", {
            type: "button",
            class: "subtab" + (editVariant === "many" ? " active" : ""),
            text: "Если 2+ подписок" + (hasManyOverride ? " •" : ""),
            onclick: () => { editVariant = "many"; sim.subs = "many"; renderEditor(); },
          })),
        el("small", { class: "muted", text: isMany ? "Пустые поля берут текст и медиа из основного вида." : "Кнопки настраиваются ниже (можно фильтровать по 1 / 2+ подписок)." }));
    }

    const varKeys = ["first_name", "brand", "name", "state", "term", "until", "days", "traffic", "pools", "pool_name", "pool_traffic", "pool_used", "pool_limit", "pool_left", "devices", "subs_count", "link", "tg_id"];
    drawPreview();

    wrap.append(el("div", { class: "card" },
      el("div", { class: "row between wrap" },
        el("div", { class: "row" }, titleEl, el("code", { text: "id: " + sc.id })),
        delBtn),
      el("div", { class: "stack gap-top" },
        el("div", { class: "row between wrap" },
          el("div", { class: "field", style: "flex:1;min-width:220px" }, el("label", { text: "Название раздела" }), nameIn),
          el("label", { class: "switch", style: "margin-top:16px" }, backCb, el("span", { text: isRoot ? "Корневой экран (без «Назад»)" : "Кнопка «Назад» внизу" }))),
        variantBar,
        el("div", { class: "field" },
          el("div", { class: "row between" }, el("label", { text: isMany ? "Текст раздела для 2+ подписок (опционально)" : "Текст раздела" }), counter),
          markdownToolbar(ta, varKeys, () => setText(ta.value)),
          ta),
        mediaEditor(mediaHolder, syncCustomMedia),
        el("div", { class: "field" }, el("label", { text: "Кнопки раздела" }), rowsEditor(sc.rows, edited)))));
  }

  function openSystemScreen(key = "sub") {
    if (!draft) return;
    selectedKind = "system";
    selectedId = SYS_SCREENS.some((x) => x.key === key) ? key : "sub";
    previewHistory = [];
    renderSidebar();
    renderEditor();
  }

  function init(cb, openLookCb) {
    onChange = cb;
    if (openLookCb) onOpenLook = openLookCb;
    $("menu-on").onchange = () => { if (!draft) return; draft.on = $("menu-on").checked; onChange(); };
    $("menu-main").onchange = () => { if (!draft) return; draft.main = $("menu-main").value; renderSidebar(); renderEditor(); onChange(); };
    $("menu-expired").onchange = () => { if (!draft) return; draft.expired = $("menu-expired").value; renderSidebar(); renderEditor(); onChange(); };
    $("menu-welcome").onchange = () => { if (!draft) return; draft.welcome = $("menu-welcome").value; renderSidebar(); renderEditor(); onChange(); };

    const addScreen = () => {
      if (!draft) return;
      draft.screens = draft.screens || [];
      if (draft.screens.length >= MAX_SCREENS) {
        K.showError(`Достигнут лимит разделов (${MAX_SCREENS}).`);
        return;
      }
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
      if (!draft || !view || !view.starter_menu) return;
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
    const incomingHash = comparable(incoming);
    const serverChanged = !saved || incomingHash !== savedHash;
    if (force || !saved || (serverChanged && !dirty())) {
      setSaved(incoming);
      draft = clone(incoming);
      renderRoots();
      renderSidebar();
      renderEditor();
    } else {
      setSaved(incoming);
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
