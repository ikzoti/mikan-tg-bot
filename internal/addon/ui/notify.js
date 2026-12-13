// Tab 2: Notifications — System Messages, Time-based Automations, and Mikan Webhooks.
"use strict";

window.NotifyTab = (() => {
  const { $, el, clone, newID, ask, attachment, tariffChips, messageEditor, setLivePreview, statsText } = K;

  let view = null;
  let saved = null;
  let savedHash = "";
  let draft = null;
  let onChange = () => {};
  const openBuiltins = new Set();
  const openRules = new Set();
  const openHooks = new Set();
  const MAX_RULES = 30;
  const MAX_SAFE_CHAT_ID = 2 ** 52;

  const HOOK_META = {
    "payment.paid": { name: "Оплата получена", hint: "Подписка оплачена или продлена", vars: ["brand", "first_name", "user_id", "data_tariff_name", "data_kind", "data_term_days", "data_amount", "data_currency", "data_provider", "data_payment_id"] },
    "payment.refunded": { name: "Возврат платежа", hint: "Удобно отправлять в чат администратора", vars: ["brand", "user_id", "data_tariff_name", "data_kind", "data_amount", "data_currency", "data_provider", "data_payment_id"] },
    "trial.started": { name: "Пробный период выдан", hint: "Онбординг сразу после активации триала", vars: ["brand", "first_name", "user_id", "link"] },
    "trial.not_given": { name: "Пробный не выдан", hint: "Оплачен повторно, нужен возврат", vars: ["brand", "first_name", "data_amount", "data_currency"] },
    "user.created": { name: "Подписка создана", hint: "Новая подписка в панели", vars: ["brand", "first_name", "user_id", "link"] },
    "user.granted": { name: "Начислен бонус", hint: "Ручное продление или бонус от админа", vars: ["brand", "first_name", "user_id"] },
    "user.switched": { name: "Смена тарифа", hint: "Подписка переведена на новый тариф", vars: ["brand", "first_name", "user_id"] },
    "user.started": { name: "Подписка активирована", hint: "Первый старт подписки", vars: ["brand", "first_name", "user_id"] },
    "user.expiring": { name: "Подписка скоро закончится", hint: "Дополнительная реакция на событие срока", vars: ["brand", "first_name", "user_id", "data_days"] },
    "user.expired": { name: "Подписка истекла", hint: "Дополнительная реакция на окончание", vars: ["brand", "first_name", "user_id"] },
    "user.removed": { name: "Подписка удалена", hint: "Удаление подписки из панели", vars: ["brand", "user_id"] },
    "traffic.90": { name: "Трафик 90%", hint: "Израсходовано 90% лимита", vars: ["brand", "first_name", "user_id"] },
    "traffic.100": { name: "Трафик 100%", hint: "Лимит трафика исчерпан", vars: ["brand", "first_name", "user_id"] },
    "device.bound": { name: "Привязано новое устройство", hint: "Полезно для уведомлений безопасности", vars: ["brand", "first_name", "data_label"] },
    "device.unbound": { name: "Устройство отвязано", hint: "Отвязка устройства от подписки", vars: ["brand", "first_name", "data_label"] },
    "node.down": { name: "Узел недоступен (админу)", hint: "Укажите ваш Telegram ID чата!", vars: ["data_name", "data_code", "data_node_id"] },
    "node.up": { name: "Узел снова онлайн (админу)", hint: "Укажите ваш Telegram ID чата!", vars: ["data_name", "data_node_id"] },
    "balance.topup": { name: "Пополнение баланса", hint: "Событие пополнения баланса", vars: ["brand", "first_name", "data_amount", "data_currency"] },
  };

  function comparable(a) {
    return JSON.stringify({
      builtin: a.builtin || {},
      rules: (a.rules || []).map((r) => ({ ...r, created: 0 })),
      hooks: a.hooks || {},
    });
  }

  function setSaved(a) {
    saved = clone(a);
    savedHash = comparable(saved);
  }

  function dirty() { return !!(saved && draft && savedHash !== comparable(draft)); }
  function getDraft() { return draft; }

  function renderBuiltins() {
    const box = $("builtins-list");
    box.replaceChildren();
    draft.builtin = draft.builtin || {};
    const groups = new Map();
    for (const b of view.builtins || []) {
      if (!groups.has(b.group)) groups.set(b.group, []);
      groups.get(b.group).push(b);
    }
    for (const [grp, items] of groups) {
      box.append(el("h3", { class: "gap-top-sm", text: grp }));
      for (const meta of items) {
        const cur = draft.builtin[meta.key] || { mode: "", message: { text: "", rows: [] } };
        const isOpen = openBuiltins.has(meta.key);
        const modeLabel = cur.mode === "own" ? "Своё сообщение" : cur.mode === "off" ? "Выключено" : "Стандартное";
        const modeBadgeClass = cur.mode === "own" ? "accent" : cur.mode === "off" ? "bad" : "";
        const st = statsText("m." + meta.key);

        const head = el("div", { class: "row between wrap", style: "cursor:pointer", onclick: () => {
          if (openBuiltins.has(meta.key)) {
            openBuiltins.delete(meta.key);
          } else {
            openBuiltins.add(meta.key);
            const pvText = cur.mode === "own" ? (cur.message?.text || "") : ((view.builtin_defaults || {})[meta.key] || "");
            const pvRows = cur.mode === "own" ? (cur.message?.rows || []) : [];
            setLivePreview({
              subtitle: meta.name + " · с примером данных",
              tip: cur.mode === "off" ? "Это уведомление сейчас выключено." : "Так уведомление придёт подписчику в Telegram.",
              text: pvText,
              rows: pvRows,
              media: cur.mode === "own" ? attachment(cur.message || {}) : null,
              sim: { status: "", tariff: "", sample: true },
            });
          }
          renderBuiltins();
        } },
          el("div", {},
            el("div", { class: "row wrap" }, el("b", { text: meta.name }), el("span", { class: "badge " + modeBadgeClass, text: modeLabel })),
            el("div", { class: "muted small", text: meta.hint + (st ? " · " + st : "") })),
          el("button", { type: "button", class: "btn tiny", text: isOpen ? "Свернуть" : "Настроить" }));

        const card = el("div", { class: "subcard" }, head);
        if (isOpen) {
          const sel = el("select");
          for (const [v, t] of [["", "Стандартное сообщение Mikan"], ["own", "Своё сообщение (Markdown + кнопки)"], ["off", "Не отправлять"]]) {
            sel.append(el("option", { value: v, text: t }));
          }
          sel.value = cur.mode || "";
          sel.onchange = () => {
            if (!sel.value) {
              delete draft.builtin[meta.key];
            } else {
              draft.builtin[meta.key] = { mode: sel.value, message: cur.message || { text: "", rows: [] } };
              if (sel.value === "own" && !draft.builtin[meta.key].message.text) {
                draft.builtin[meta.key].message.text = (view.builtin_defaults || {})[meta.key] || "";
              }
            }
            onChange();
            renderBuiltins();
          };

          const body = el("div", { class: "stack gap-top" },
            el("div", { class: "field narrow-input" }, el("label", { text: "Режим отправки" }), sel));

          if (meta.panel && view.panel_notify && view.panel_notify[meta.key] === false) {
            body.append(el("div", { class: "banner warn small", text: "В панели Mikan это напоминание сейчас выключено («Настроить → Напоминания клиентам»)." }));
          }
          if (cur.mode === "own") {
            const varKeys = (meta.vars || "").split(/\s+/).filter(Boolean).map((x) => x.replace(/[{}]/g, ""));
            body.append(messageEditor(draft.builtin[meta.key].message, onChange, varKeys, meta.name));
          } else if (!cur.mode) {
            const defTxt = (view.builtin_defaults || {})[meta.key] || "";
            if (defTxt) body.append(el("div", { class: "field" }, el("label", { text: "Текущий стандартный текст" }), el("pre", { class: "code", style: "white-space:pre-wrap;padding:8px", text: defTxt })));
          }
          card.append(body);
        }
        box.append(card);
      }
    }
  }

  function renderRules() {
    const box = $("rules-list");
    box.replaceChildren();
    $("rule-add").disabled = false;
    const rules = draft.rules || [];
    if (!rules.length) {
      box.append(el("p", { class: "empty", text: "Автоцепочек пока нет. Нажмите «+ Автосообщение», чтобы настроить напоминания или дожим." }));
      return;
    }

    rules.forEach((r, idx) => {
      const trigMeta = (view.triggers || []).find((t) => t.key === r.trigger);
      const isOpen = openRules.has(r.id);
      const st = statsText("r." + r.id);

      const toggle = el("input", { type: "checkbox" });
      toggle.checked = !!r.on;
      toggle.onclick = (ev) => ev.stopPropagation();
      toggle.onchange = () => { r.on = toggle.checked; onChange(); renderRules(); };

      const head = el("div", { class: "row between wrap", style: "cursor:pointer", onclick: () => {
        if (openRules.has(r.id)) {
          openRules.delete(r.id);
        } else {
          openRules.add(r.id);
          setLivePreview({
            subtitle: (r.name || "Автосообщение") + " · с примером данных",
            tip: "Предпросмотр автосообщения.",
            text: r.message?.text || "",
            rows: r.message?.rows || [],
            media: attachment(r.message || {}),
            sim: { status: "", tariff: "", sample: true },
          });
        }
        renderRules();
      } },
        el("div", { class: "row wrap" },
          el("label", { class: "switch", onclick: (e) => e.stopPropagation() }, toggle),
          el("div", {},
            el("div", { class: "row wrap" },
              el("b", { text: r.name || "Без названия" }),
              el("span", { class: "badge " + (r.on ? "good" : ""), text: r.on ? "Вкл" : "Выкл" }),
              trigMeta ? el("span", { class: "badge", text: trigMeta.name }) : null,
              r.delay ? el("span", { class: "badge", text: formatDelay(r.delay) }) : null),
            st ? el("div", { class: "muted small", text: st }) : null)),
        el("button", { type: "button", class: "btn tiny", text: isOpen ? "Свернуть" : "Редактировать" }));

      const card = el("div", { class: "subcard" }, head);
      if (isOpen) {
        const nameIn = el("input", { type: "text", maxlength: "60", value: r.name || "", placeholder: "Название правила" });
        nameIn.oninput = () => { r.name = nameIn.value; onChange(); };

        const trigSel = el("select");
        for (const t of view.triggers || []) trigSel.append(el("option", { value: t.key, text: t.name }));
        trigSel.value = r.trigger || "no_sub";
        trigSel.onchange = () => { r.trigger = trigSel.value; onChange(); renderRules(); };

        const delayIn = el("input", { type: "number", min: "0", max: "86400", step: "1", value: String(r.delay || 0) });
        delayIn.oninput = () => {
          r.delay = Math.min(86400, Math.max(0, Math.trunc(Number(delayIn.value) || 0)));
          onChange();
        };

        const quickDelays = el("div", { class: "row wrap" }, ...[[0, "сразу"], [60, "1 ч"], [120, "2 ч"], [360, "6 ч"], [1440, "1 дн"], [4320, "3 дн"]].map(([m, lbl]) =>
          el("button", { type: "button", class: "btn tiny", text: lbl, onclick: () => { r.delay = m; delayIn.value = String(m); onChange(); } })));

        const delBtn = el("button", {
          type: "button", class: "btn small danger", text: "Удалить правило",
          onclick: () => ask(delBtn, "Удалить автосообщение?", () => {
            rules.splice(idx, 1);
            openRules.delete(r.id);
            onChange();
            renderRules();
          }, "Удалить"),
        });

        const body = el("div", { class: "stack gap-top" },
          el("div", { class: "grid-2" },
            el("div", { class: "field" }, el("label", { text: "Название" }), nameIn),
            el("div", { class: "field" }, el("label", { text: "Событие-триггер" }), trigSel)),
          el("div", { class: "field" },
            el("label", { text: "Сдвиг по времени (в минутах; 0 — сразу)" }),
            el("div", { class: "row wrap" }, el("div", { style: "width:140px" }, delayIn), quickDelays)));

        if (trigMeta && trigMeta.sub) {
          body.append(el("div", { class: "field" },
            el("label", { text: "Только для тарифов (пусто — любые)" }),
            tariffChips(r.tariffs || [], view.tariffs || [], (sel) => {
              r.tariffs = sel;
              onChange();
            })));
        }

        if (r.trigger === "expiring") {
          const daysSel = el("select");
          for (const [val, txt] of [["0", "Оба напоминания (за 3 дня и за 1 день)"], ["3", "Только за 3 дня"], ["1", "Только за 1 день"]]) {
            daysSel.append(el("option", { value: val, text: txt }));
          }
          daysSel.value = String(r.days || 0);
          daysSel.onchange = () => { r.days = Number(daysSel.value) || 0; onChange(); };
          body.append(el("div", { class: "field narrow-input" }, el("label", { text: "На какое напоминание срабатывать" }), daysSel));
        }

        if (r.trigger === "paid") {
          const firstCb = el("input", { type: "checkbox" });
          firstCb.checked = !!r.first;
          firstCb.onchange = () => { r.first = firstCb.checked; onChange(); };
          body.append(el("label", { class: "switch" }, firstCb, el("span", { text: "Только при первой покупке новой подписки" })));
        }

        if (trigMeta && trigMeta.notice) {
          const repCb = el("input", { type: "checkbox" });
          repCb.checked = !!r.replace;
          repCb.onchange = () => { r.replace = repCb.checked; onChange(); };
          body.append(el("label", { class: "switch" }, repCb, el("span", { text: "Заменить стандартное напоминание панели этим сообщением" })));
        }

        r.message = r.message || { text: "", rows: [] };
        body.append(messageEditor(r.message, onChange, null, r.name || "Автосообщение"));
        body.append(el("div", { class: "row" }, delBtn));
        card.append(body);
      }
      box.append(card);
    });
  }

  function renderHooks() {
    $("hooks-warn").hidden = !!(view && view.hook_ready);
    const box = $("hooks-list");
    box.replaceChildren();
    draft.hooks = draft.hooks || {};

    for (const typ of view.hook_types || []) {
      const meta = HOOK_META[typ] || { name: typ, hint: "", vars: ["brand", "first_name", "event", "user_id"] };
      const cur = draft.hooks[typ] || { on: false, chat: 0, message: { text: "", rows: [] } };
      const isOpen = openHooks.has(typ);
      const st = statsText("h." + typ);

      const head = el("div", { class: "row between wrap", style: "cursor:pointer", onclick: () => {
        if (openHooks.has(typ)) {
          openHooks.delete(typ);
        } else {
          openHooks.add(typ);
          setLivePreview({
            subtitle: meta.name + " · с примером данных",
            tip: "Предпросмотр реакции на событие " + typ + ".",
            text: cur.message?.text || "",
            rows: cur.message?.rows || [],
            media: attachment(cur.message || {}),
            sim: { status: "", tariff: "", sample: true },
          });
        }
        renderHooks();
      } },
        el("div", {},
          el("div", { class: "row wrap" },
            el("code", { text: typ }),
            el("b", { text: meta.name }),
            el("span", { class: "badge " + (cur.on ? "good" : ""), text: cur.on ? "Вкл" : "Выкл" }),
            cur.chat ? el("span", { class: "badge accent", text: "чат " + cur.chat }) : null),
          el("div", { class: "muted small", text: meta.hint + (st ? " · " + st : "") })),
        el("button", { type: "button", class: "btn tiny", text: isOpen ? "Свернуть" : "Настроить" }));

      const card = el("div", { class: "subcard" }, head);
      if (isOpen) {
        const pruneOrKeepHook = () => {
          const hasMsg = Boolean((cur.message?.text || "").trim() || (cur.message?.rows && cur.message.rows.length) || attachment(cur.message || {}));
          if (!cur.on && !cur.chat && !hasMsg) {
            delete draft.hooks[typ];
          } else {
            draft.hooks[typ] = cur;
          }
        };
        const onCb = el("input", { type: "checkbox" });
        onCb.checked = !!cur.on;
        onCb.onchange = () => { cur.on = onCb.checked; pruneOrKeepHook(); onChange(); renderHooks(); };

        const chatIn = el("input", {
          type: "text", inputmode: "numeric", spellcheck: "false",
          value: cur.chat ? String(cur.chat) : "",
          placeholder: typ.startsWith("node.") ? "Обязательно: Telegram ID чата админа" : "Пусто — отправить подписчику из события",
        });
        const checkChatValidity = () => {
          const v = chatIn.value.trim();
          const num = /^-?\d+$/.test(v) ? Number(v) : NaN;
          const badFormat = v !== "" && (!Number.isSafeInteger(num) || Math.abs(num) > MAX_SAFE_CHAT_ID);
          const missingNodeChat = typ.startsWith("node.") && cur.on && !cur.chat;
          chatIn.classList.toggle("invalid", badFormat || missingNodeChat);
        };
        checkChatValidity();
        chatIn.oninput = () => {
          const v = chatIn.value.trim();
          const num = /^-?\d+$/.test(v) ? Number(v) : 0;
          cur.chat = (/^-?\d+$/.test(v) && Number.isSafeInteger(num) && Math.abs(num) <= MAX_SAFE_CHAT_ID) ? num : 0;
          checkChatValidity();
          pruneOrKeepHook();
          onChange();
        };

        cur.message = cur.message || { text: "", rows: [] };
        card.append(el("div", { class: "stack gap-top" },
          el("label", { class: "switch" }, onCb, el("span", { text: "Отправлять реакцию при событии " + typ })),
          el("div", { class: "field narrow-input" }, el("label", { text: "ID чата получателя (пусто = клиент из события)" }), chatIn),
          messageEditor(cur.message, () => { pruneOrKeepHook(); onChange(); }, meta.vars, meta.name)));
      }
      box.append(card);
    }
  }

  function formatDelay(min) {
    if (!min) return "сразу";
    if (min % 1440 === 0) return (min / 1440) + " дн.";
    if (min % 60 === 0) return (min / 60) + " ч.";
    return min + " мин.";
  }

  function init(cb) {
    onChange = cb;
    const panel = document.querySelector('[data-panel="notify"]');
    for (const btn of panel.querySelectorAll(".subtab")) {
      btn.onclick = () => {
        for (const b of panel.querySelectorAll(".subtab")) b.classList.toggle("active", b === btn);
        for (const p of panel.querySelectorAll(".subpanel")) p.hidden = p.dataset.subpanel !== btn.dataset.subtab;
      };
    }
    $("rule-add").onclick = () => {
      if (!draft) return;
      draft.rules = draft.rules || [];
      if (draft.rules.length >= MAX_RULES) {
        K.showError(`Достигнут лимит автосообщений (${MAX_RULES}).`);
        return;
      }
      const id = newID();
      draft.rules.push({
        id, name: "Новое автосообщение", on: true, trigger: "no_sub", delay: 60,
        tariffs: [], message: { text: "", rows: [] },
      });
      openRules.add(id);
      onChange();
      renderRules();
    };
  }

  function applyView(v, force) {
    view = v;
    $("hooks-warn").hidden = !!(v && v.hook_ready);
    const raw = clone(v.auto || {});
    const incoming = {
      rules: Array.isArray(raw.rules) ? raw.rules : [],
      builtin: raw.builtin || {},
      hooks: raw.hooks || {},
    };
    const incomingHash = comparable(incoming);
    const serverChanged = !saved || incomingHash !== savedHash;
    if (force || !saved || (serverChanged && !dirty())) {
      setSaved(incoming);
      draft = clone(incoming);
      renderBuiltins();
      renderRules();
      renderHooks();
    } else {
      setSaved(incoming);
    }
  }

  function syncPreview() {
    if (!view || !draft) return;
    const firstKey = openBuiltins.values().next().value;
    if (firstKey) {
      const meta = (view.builtins || []).find((b) => b.key === firstKey);
      const cur = (draft.builtin || {})[firstKey] || { mode: "", message: { text: "", rows: [] } };
      if (meta) {
        const pvText = cur.mode === "own" ? (cur.message?.text || "") : ((view.builtin_defaults || {})[firstKey] || "");
        const pvRows = cur.mode === "own" ? (cur.message?.rows || []) : [];
        setLivePreview({
          subtitle: meta.name + " · с примером данных",
          tip: cur.mode === "off" ? "Это уведомление сейчас выключено." : "Так уведомление придёт подписчику в Telegram.",
          text: pvText,
          rows: pvRows,
          media: cur.mode === "own" ? attachment(cur.message || {}) : null,
          sim: { status: "", tariff: "", sample: true },
        });
      }
    }
  }

  function revert() {
    if (!saved) return;
    draft = clone(saved);
    renderBuiltins();
    renderRules();
    renderHooks();
  }

  return { init, applyView, dirty, getDraft, revert, syncPreview };
})();
