// Tab 4: Custom Emoji Library (with JSON bulk import), System Button Look, Inline Emoji Map, and Texts.
"use strict";

window.LookTab = (() => {
  const { $, el, STYLE_NAMES, EMOJI_ID_RE, emojiInput } = K;

  let view = null;
  let draft = null;
  let onChange = () => {};
  let emojiRows = [];

  function parseBulkEmojiJSON(raw) {
    const parsed = JSON.parse(raw);
    const items = [];
    const push = (id, name, char = "") => {
      const cleanId = String(id || "").trim();
      if (!EMOJI_ID_RE.test(cleanId)) return;
      items.push({ id: cleanId, name: String(name || cleanId).trim().slice(0, 48), char: String(char || "").trim().slice(0, 8) });
    };
    if (Array.isArray(parsed)) {
      for (const it of parsed) {
        if (it && typeof it === "object") push(it.id || it.custom_emoji_id, it.name || it.label || it.title, it.char || it.emoji);
      }
    } else if (parsed && typeof parsed === "object") {
      for (const [k, v] of Object.entries(parsed)) {
        if (typeof v === "string" || typeof v === "number") {
          push(v, k);
        } else if (v && typeof v === "object") {
          push(v.id || v.custom_emoji_id || v.dark, v.name || v.label || k, v.char || v.emoji);
        }
      }
    }
    return items;
  }

  const MAX_LIBRARY = 300;
  const MAX_EMOJI_MAP = 150;

  function filterLibrary() {
    const box = $("lib-list");
    const q = ($("lib-search").value || "").trim().toLowerCase();
    const cards = box.querySelectorAll(".lib-card");
    let shown = 0;
    for (const card of cards) {
      const hit = !q || (card.dataset.search || "").includes(q);
      card.hidden = !hit;
      if (hit) shown++;
    }
    const emptyEl = box.querySelector(".lib-empty-msg");
    if (emptyEl) {
      emptyEl.hidden = shown > 0;
      emptyEl.textContent = cards.length ? "Ничего не найдено." : "Библиотека пуста. Добавьте эмодзи вручную или через «Импорт JSON».";
    }
  }

  function renderLibrary() {
    const box = $("lib-list");
    box.replaceChildren();
    draft.look.library = draft.look.library || [];
    const list = draft.look.library;
    $("lib-count").textContent = `В библиотеке: ${list.length} / ${MAX_LIBRARY}`;

    const emptyEl = el("p", {
      class: "empty small lib-empty-msg",
      text: "Библиотека пуста. Добавьте эмодзи вручную или через «Импорт JSON».",
    });
    box.append(emptyEl);

    for (const it of list) {
      const charIn = el("input", { type: "text", maxlength: "8", style: "width:54px;text-align:center", value: it.char || "", placeholder: "✨" });
      const nameIn = el("input", { type: "text", maxlength: "48", value: it.name || "", placeholder: "Название (напр. Подписка)" });
      const idIn = el("input", { type: "text", inputmode: "numeric", spellcheck: "false", value: it.id || "", placeholder: "ID эмодзи (5–25 цифр)" });
      const checkId = () => idIn.classList.toggle("invalid", !EMOJI_ID_RE.test(idIn.value.trim()));
      checkId();

      const delBtn = el("button", {
        type: "button", class: "btn tiny danger", text: "×", title: "Удалить",
        onclick: () => {
          const idx = list.indexOf(it);
          if (idx >= 0) list.splice(idx, 1);
          renderLibrary();
          onChange();
        },
      });

      const card = el("div", { class: "lib-card" },
        el("div", { class: "row" }, charIn, nameIn, delBtn),
        idIn);
      const syncSearch = () => {
        card.dataset.search = ((it.name || "") + " " + (it.id || "") + " " + (it.char || "")).toLowerCase();
      };
      syncSearch();

      charIn.oninput = () => { it.char = charIn.value; syncSearch(); onChange(); };
      nameIn.oninput = () => { it.name = nameIn.value; syncSearch(); onChange(); };
      idIn.oninput = () => { it.id = idIn.value.trim(); checkId(); syncSearch(); onChange(); };

      box.append(card);
    }
    filterLibrary();
  }

  function renderEmojiMap() {
    const box = $("emoji-map");
    box.replaceChildren();
    if (!emojiRows.length) {
      box.append(el("p", { class: "empty small", text: "Замен пока нет — эмодзи в текстах остаются обычными." }));
      return;
    }
    emojiRows.forEach((r, idx) => {
      const ch = el("input", { type: "text", value: r.c, placeholder: "⚡️", style: "text-align:center" });
      ch.oninput = () => { r.c = ch.value; syncEmojiMap(); };
      const idWrap = emojiInput(r.id, (val) => { r.id = val; syncEmojiMap(); }, "ID кастомного эмодзи");
      const del = el("button", { type: "button", class: "btn small danger", text: "Убрать", onclick: () => { emojiRows.splice(idx, 1); syncEmojiMap(); renderEmojiMap(); } });
      box.append(el("div", { class: "emoji-map-row" }, ch, idWrap, del));
    });
  }

  function syncEmojiMap() {
    const m = {};
    for (const r of emojiRows) {
      if (r.c.trim() && r.id.trim()) m[r.c.trim()] = r.id.trim();
    }
    draft.look.emoji = m;
    onChange();
  }

  function renderSystemIcons() {
    const box = $("sys-icons");
    box.replaceChildren();
    draft.look.icons = draft.look.icons || {};
    for (const b of (view && view.buttons) || []) {
      const cur = draft.look.icons[b.key] || { id: "", style: "" };
      const swatch = el("span", { class: "swatch " + (cur.style || "") });
      const styleSel = el("select");
      for (const s of (view.styles || ["", "primary", "success", "danger"])) {
        styleSel.append(el("option", { value: s, text: STYLE_NAMES[s] || s }));
      }
      styleSel.value = cur.style || "";
      const update = (idVal, styleVal) => {
        swatch.className = "swatch " + (styleVal || "");
        if (idVal || styleVal) {
          draft.look.icons[b.key] = { id: idVal, style: styleVal };
          if (!draft.look.on) {
            draft.look.on = true;
            $("look-on").checked = true;
          }
        } else {
          delete draft.look.icons[b.key];
        }
        onChange();
      };
      const iconWrap = emojiInput(cur.id || "", (val) => update(val, styleSel.value), "ID эмодзи");
      styleSel.onchange = () => update((draft.look.icons[b.key]?.id) || "", styleSel.value);

      box.append(el("div", { class: "icon-row" },
        el("div", {}, el("b", { class: "small", text: b.name }), b.hint ? el("div", { class: "muted small", text: b.hint }) : null),
        iconWrap,
        el("div", { class: "row" }, swatch, styleSel)));
    }
  }

  function updateTextCount() {
    const phraseKeys = new Set(((view && view.texts) || []).filter((t) => !t.base).map((t) => t.key));
    const n = Object.entries(draft.texts || {}).filter(([k, v]) => phraseKeys.has(k) && String(v).trim()).length;
    $("texts-count").textContent = n ? "Изменено фраз: " + n : "Все фразы стандартные";
  }

  function filterTexts() {
    const q = ($("texts-search").value || "").trim().toLowerCase();
    for (const det of $("texts-list").querySelectorAll(".text-group")) {
      let shown = 0;
      for (const row of det.querySelectorAll(".text-row")) {
        const hit = !q || row.dataset.search.includes(q);
        row.hidden = !hit;
        if (hit) shown++;
      }
      det.hidden = Boolean(q && !shown);
      if (q && shown) det.open = true;
    }
  }

  function renderTexts() {
    const box = $("texts-list");
    box.replaceChildren();
    draft.texts = draft.texts || {};
    const groups = new Map();
    for (const t of (view && view.texts) || []) {
      // Full screen templates (with .base) live unified inside «Меню и экраны».
      if (t.base) continue;
      if (!groups.has(t.group)) groups.set(t.group, []);
      groups.get(t.group).push(t);
    }
    for (const [grpName, items] of groups) {
      const changedIn = items.filter((t) => (draft.texts[t.key] || "").trim()).length;
      const badge = el("span", { class: "badge" + (changedIn ? " accent" : ""), text: changedIn ? "изменено: " + changedIn : String(items.length) });
      const det = el("details", { class: "text-group" }, el("summary", {}, el("b", { text: grpName }), badge));
      if (changedIn || box.childElementCount === 0) det.open = true;

      for (const t of items) {
        const val = draft.texts[t.key] || "";
        const isTpl = !!t.base;
        const isLong = isTpl || (t.default || "").length > 70 || (t.default || "").includes("\n");
        const input = isLong
          ? el("textarea", { rows: String(isTpl ? 5 : 2), spellcheck: "false", placeholder: t.default || "Пусто — стандартный текст Mikan" })
          : el("input", { type: "text", spellcheck: "false", placeholder: t.default || "" });
        input.value = val;
        input.dataset.key = t.key;

        const resetBtn = el("button", { type: "button", class: "btn tiny", text: "Сбросить", disabled: !val });
        const row = el("div", { class: "text-row", "data-search": (t.title + " " + (t.default || "") + " " + val).toLowerCase() },
          el("div", { class: "row between wrap" }, el("span", { class: "small", style: "font-weight:600", text: t.title }), resetBtn),
          input,
          t.vars ? el("small", { class: "muted", text: "Переменные: " + t.vars }) : null,
          t.hint ? el("small", { class: "muted", text: t.hint }) : null,
          isTpl ? el("div", {}, el("button", { type: "button", class: "btn tiny", text: "Взять за основу шаблон Mikan", onclick: () => setVal(t.base) })) : null);
        const setVal = (v) => {
          input.value = v;
          if (v.trim()) draft.texts[t.key] = v; else delete draft.texts[t.key];
          row.dataset.search = (t.title + " " + (t.default || "") + " " + v).toLowerCase();
          resetBtn.disabled = !v;
          const n = items.filter((x) => (draft.texts[x.key] || "").trim()).length;
          badge.textContent = n ? "изменено: " + n : String(items.length);
          badge.className = "badge" + (n ? " accent" : "");
          updateTextCount();
          onChange();
        };
        input.oninput = () => setVal(input.value);
        resetBtn.onclick = () => setVal("");
        det.append(row);
      }
      box.append(det);
    }
    updateTextCount();
    filterTexts();
  }

  function init(cb) {
    onChange = cb;
    const panel = document.querySelector('[data-panel="look"]');
    for (const btn of panel.querySelectorAll(".subtab")) {
      btn.onclick = () => {
        for (const b of panel.querySelectorAll(".subtab")) b.classList.toggle("active", b === btn);
        for (const p of panel.querySelectorAll(".subpanel")) p.hidden = p.dataset.subpanel !== btn.dataset.subtab;
        $("texts-count").hidden = btn.dataset.subtab !== "texts";
      };
    }
    $("look-on").onchange = () => { if (!draft) return; draft.look.on = $("look-on").checked; onChange(); };
    $("look-strip").onchange = () => { if (!draft) return; draft.look.strip_emoji = $("look-strip").checked; onChange(); };
    $("lib-search").oninput = () => { if (!draft) return; filterLibrary(); };
    $("texts-search").oninput = () => filterTexts();

    $("lib-add").onclick = () => {
      if (!draft) return;
      draft.look.library = draft.look.library || [];
      if (draft.look.library.length >= MAX_LIBRARY) {
        K.showError(`Достигнут лимит библиотеки эмодзи (${MAX_LIBRARY}).`);
        return;
      }
      draft.look.library.unshift({ id: "", name: "", char: "" });
      renderLibrary();
      onChange();
    };

    $("lib-import-toggle").onclick = () => { $("lib-import-box").hidden = !$("lib-import-box").hidden; };
    $("lib-import-run").onclick = () => {
      if (!draft) return;
      try {
        const items = parseBulkEmojiJSON($("lib-import-text").value);
        if (!items.length) {
          $("lib-import-state").textContent = "Не найдено валидных ID эмодзи (5–25 цифр).";
          return;
        }
        draft.look.library = draft.look.library || [];
        const existing = new Set(draft.look.library.map((x) => x.id));
        let added = 0;
        for (const it of items) {
          if (!existing.has(it.id) && draft.look.library.length < MAX_LIBRARY) {
            draft.look.library.push(it);
            existing.add(it.id);
            added++;
          }
        }
        $("lib-import-state").textContent = `Импортировано новых эмодзи: ${added} (всего в файле: ${items.length}). Нажмите «Сохранить».`;
        $("lib-import-text").value = "";
        renderLibrary();
        onChange();
      } catch (err) {
        $("lib-import-state").textContent = "Ошибка JSON: " + err.message;
      }
    };

    $("emoji-add").onclick = () => {
      if (!draft) return;
      if (emojiRows.length >= MAX_EMOJI_MAP) {
        K.showError(`Достигнут лимит замен эмодзи (${MAX_EMOJI_MAP}).`);
        return;
      }
      emojiRows.push({ c: "", id: "" });
      renderEmojiMap();
    };
  }

  function updateView(v) {
    view = v;
  }

  function bindDraft(v, d) {
    view = v;
    draft = d;
    $("look-on").checked = !!draft.look.on;
    $("look-strip").checked = !!draft.look.strip_emoji;
    for (const id of ["look-on", "look-strip", "lib-add", "lib-search", "lib-import-toggle", "lib-import-run", "emoji-add", "texts-search"]) $(id).disabled = false;
    emojiRows = Object.entries(draft.look.emoji || {}).map(([c, id]) => ({ c, id }));
    renderLibrary();
    renderEmojiMap();
    renderSystemIcons();
    renderTexts();
  }

  function syncFromDraft() {
    if (!draft) return;
    $("look-on").checked = !!draft.look.on;
    $("look-strip").checked = !!draft.look.strip_emoji;
    renderSystemIcons();
    renderTexts();
  }

  return { init, bindDraft, updateView, syncFromDraft };
})();
