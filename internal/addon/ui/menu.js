// Tab 1: Unified Menu Constructor with Screen Map and Interactive Telegram Preview.
"use strict";

window.MenuTab = (() => {
  const { $, el, clone, newID, ask, attachment, mediaEditor, markdownToolbar, rowsEditor, setLivePreview } = K;

  let view = null;
  let saved = null;
  let draft = null;
  let selectedId = "";
  let previewHistory = [];
  let sim = { status: "", tariff: "", sample: true };
  let onChange = () => {};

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

  function renderSidebar() {
    const box = $("screen-list");
    const health = $("menu-health");
    box.replaceChildren();
    health.replaceChildren();

    const screens = draft.screens || [];
    const hasScreens = screens.length > 0;
    $("menu-populated").hidden = !hasScreens;
    $("menu-empty").hidden = hasScreens;
    $("menu-on-wrap").hidden = !hasScreens;
    $("menu-starter").hidden = !hasScreens;
    if (!hasScreens) {
      return;
    }

    const g = analyzeGraph(draft);
    if (g.broken.length) {
      health.append(el("div", { class: "banner bad small", text: "Битых ссылок на разделы: " + g.broken.length }));
    } else if (g.orphans.length) {
      health.append(el("div", { class: "banner warn small", text: "Недостижимых разделов (нет кнопок входа): " + g.orphans.length }));
    } else {
      health.append(el("div", { class: "pill good", text: "✓ Все разделы связаны корректно" }));
    }

    if (!screens.some((s) => s.id === selectedId)) {
      selectedId = draft.main || screens[0].id;
    }

    for (const s of screens) {
      const badges = [];
      if (s.id === draft.main) badges.push(el("span", { class: "badge accent", text: "Главное" }));
      if (s.id === draft.expired) badges.push(el("span", { class: "badge warn", text: "Истёкшая" }));
      if (s.id === draft.welcome) badges.push(el("span", { class: "badge good", text: "Первый экран" }));
      if (g.orphans.includes(s.id)) badges.push(el("span", { class: "badge bad", text: "Нет входа" }));

      const btnCount = (s.rows || []).reduce((acc, r) => acc + r.length, 0);
      const outTargets = [...new Set(g.outgoing.get(s.id) || [])];

      const item = el("button", {
        type: "button",
        class: "screen-item" + (s.id === selectedId ? " active" : ""),
        onclick: () => { selectedId = s.id; previewHistory = []; renderSidebar(); renderEditor(); },
      },
        el("div", { class: "screen-item-top" },
          el("span", { text: s.name || s.id }),
          el("code", { text: s.id })),
        badges.length ? el("div", { class: "badges" }, badges) : null,
        el("div", { class: "muted small", text: "Кнопок: " + btnCount + (outTargets.length ? " · ведёт в: " + outTargets.join(", ") : "") }));
      box.append(item);
    }
  }

  function syncPreview() {
    if (!draft) return;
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
      extraRows.push([{ label: "⬅️ Назад", do: "screen", to: previewHistory[previewHistory.length - 1] || draft.main || "" }]);
    }

    setLivePreview({
      subtitle: (sc ? (shown.name || shown.id) : "Стандартное меню Mikan") + " · с примером данных",
      tip: sc ? "Нажимайте на кнопки разделов в превью, чтобы проверить переходы." : "Нажмите «Стандартное меню Mikan», чтобы отредактировать этот шаблон.",
      text: shown.text,
      rows: shown.rows,
      media: attachment(shown),
      sim,
      simControls: [statusSel, tariffSel, el("label", { class: "switch small" }, sampleCb, el("span", { text: "Пример" }))],
      extraRows,
      onBack: previewHistory.length ? () => {
        const prev = previewHistory.pop();
        if (prev && screens.some((x) => x.id === prev)) {
          selectedId = prev;
          renderSidebar();
          renderEditor();
        }
      } : null,
      onNavigate: sc ? (targetId) => {
        if (screens.some((x) => x.id === targetId)) {
          previewHistory.push(sc.id);
          selectedId = targetId;
          renderSidebar();
          renderEditor();
        }
      } : null,
    });
  }

  function renderEditor() {
    const wrap = $("screen-editor");
    wrap.replaceChildren();
    const screens = draft.screens || [];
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

  function init(cb) {
    onChange = cb;
    $("menu-on").onchange = () => { draft.on = $("menu-on").checked; onChange(); };
    $("menu-main").onchange = () => { draft.main = $("menu-main").value; renderSidebar(); renderEditor(); onChange(); };
    $("menu-expired").onchange = () => { draft.expired = $("menu-expired").value; renderSidebar(); renderEditor(); onChange(); };
    $("menu-welcome").onchange = () => { draft.welcome = $("menu-welcome").value; renderSidebar(); renderEditor(); onChange(); };

    const addScreen = () => {
      const id = newID();
      draft.screens.push({ id, name: "Новый раздел", text: "", rows: [], back: true });
      if (!draft.main) draft.main = id;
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

  return { init, applyView, dirty, getDraft, revert, syncPreview };
})();
