// Shared RPC transport, exact Telegram Markdown previewer, and reusable UI widgets.
"use strict";

window.K = (() => {
  const $ = (id) => document.getElementById(id);
  const clone = (v) => JSON.parse(JSON.stringify(v));
  const newID = () => Math.random().toString(36).slice(2, 10).replace(/[^a-z0-9]/g, "x");

  const STYLE_NAMES = { "": "Обычный", primary: "Синий", success: "Зелёный", danger: "Красный" };
  const MEDIA_NAMES = { photo: "Фото", video: "Видео", animation: "GIF", document: "Документ" };
  const EMOJI_ID_RE = /^\d{5,25}$/;

  let seq = 0;
  const waiting = new Map();
  window.addEventListener("message", (ev) => {
    if (ev.source !== window.parent) return;
    const m = ev.data;
    if (!m || m.type !== "rpc-result" || !waiting.has(m.id)) return;
    const { resolve, timer } = waiting.get(m.id);
    clearTimeout(timer);
    waiting.delete(m.id);
    resolve({ status: m.status, body: m.body });
  });

  function rpc(method, path, body, wait = 45000, tries = 1) {
    return new Promise((resolve) => {
      let done = false;
      const ids = [];
      const finish = (r) => {
        if (done) return;
        done = true;
        for (const id of ids) {
          const w = waiting.get(id);
          if (w) clearTimeout(w.timer);
          waiting.delete(id);
        }
        resolve(r);
      };
      const ask = (left) => {
        const id = "c" + ++seq;
        ids.push(id);
        const timer = setTimeout(() => (left > 1 ? ask(left - 1) : finish({ status: 0, body: { code: "timeout" } })), wait);
        waiting.set(id, { resolve: finish, timer });
        window.parent.postMessage({ type: "rpc", id, method, path, body }, "*");
      };
      ask(tries);
    });
  }

  const failText = (r) =>
    (r.body && r.body.message) ||
    (r.status === 0 ? "Панель не ответила." : r.status === 502 ? "Аддон не отвечает панели." : "Ошибка " + r.status + (r.body && r.body.code ? " (" + r.body.code + ")" : ""));

  function el(tag, attrs, ...kids) {
    const n = document.createElement(tag);
    for (const [k, v] of Object.entries(attrs || {})) {
      if (v == null || v === false) continue;
      if (k === "class") n.className = v;
      else if (k === "text") n.textContent = v;
      else if (k.startsWith("on")) n.addEventListener(k.slice(2), v);
      else n.setAttribute(k, v === true ? "" : v);
    }
    if ((tag === "input" || tag === "textarea") && !n.hasAttribute("autocomplete")) {
      n.setAttribute("autocomplete", "off");
    }
    for (const k of kids.flat()) {
      if (k != null && k !== false) n.append(k.nodeType ? k : document.createTextNode(String(k)));
    }
    return n;
  }

  function ago(unix) {
    if (!unix) return "—";
    const s = Math.max(0, Math.round(Date.now() / 1000 - unix));
    if (s < 60) return "только что";
    const m = Math.round(s / 60);
    if (m < 60) return m + " мин назад";
    const h = Math.round(m / 60);
    if (h < 48) return h + " ч назад";
    return Math.round(h / 24) + " дн назад";
  }

  function fmtTime(unix) {
    if (!unix) return "—";
    return new Date(unix * 1000).toLocaleString("ru-RU", { day: "2-digit", month: "2-digit", hour: "2-digit", minute: "2-digit", second: "2-digit" });
  }

  function showError(text) {
    const node = $("error");
    node.textContent = text || "";
    node.hidden = !text;
    if (text && node.scrollIntoView) {
      node.scrollIntoView({ behavior: "smooth", block: "nearest" });
    }
  }

  let toastTimer = null;
  function toast(msg = "Сохранено") {
    const t = $("toast");
    t.textContent = msg;
    t.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => (t.hidden = true), 2000);
  }

  async function copyText(text, fallbackInput, okMsg = "Скопировано") {
    try {
      if (navigator.clipboard && navigator.clipboard.writeText) {
        await navigator.clipboard.writeText(text);
        toast(okMsg);
        return true;
      }
    } catch {}
    try {
      if (fallbackInput) {
        fallbackInput.focus();
        fallbackInput.select();
        if (document.execCommand && document.execCommand("copy")) {
          toast(okMsg);
          return true;
        }
        toast("Выделено — нажмите Ctrl+C");
        return false;
      }
      const tmp = el("textarea", { style: "position:fixed;opacity:0;pointer-events:none" });
      tmp.value = text;
      document.body.append(tmp);
      tmp.focus();
      tmp.select();
      const ok = !!(document.execCommand && document.execCommand("copy"));
      tmp.remove();
      if (ok) toast(okMsg);
      return ok;
    } catch {
      return false;
    }
  }

  function ask(btn, question, yes, yesLabel = "Да", onCancel = null) {
    const box = el("span", { class: "ask-box" },
      el("span", { text: question }),
      el("button", { type: "button", class: "btn tiny danger", text: yesLabel, onclick: () => { box.replaceWith(btn); yes(); } }),
      el("button", { type: "button", class: "btn tiny", text: "Отмена", onclick: () => { box.replaceWith(btn); if (onCancel) onCancel(); } }));
    btn.replaceWith(box);
  }

  function escHTML(s) {
    return String(s).replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;").replace(/'/g, "&#39;");
  }

  // Exact XSS-safe Markdown preview matching Go's internal/tgbot/markdown.go:
  // **bold**, *italic*, _italic_, __underline__, ~~strike~~, ||spoiler||, `code`, ```block```, > quote, # heading, [label](url).
  function fillVarsHTML(s, sampleVars) {
    return s.replace(/\{([a-z0-9_]+)\}/g, (m, k) => {
      if (sampleVars && Object.prototype.hasOwnProperty.call(sampleVars, k) && sampleVars[k] != null) {
        return escHTML(sampleVars[k]);
      }
      return `<span class="var-hl">${m}</span>`;
    });
  }

  function renderInline(src, sampleVars) {
    const tokens = [];
    let s = escHTML(src);
    let mark = "\uE000";
    while (s.includes(mark)) mark += "\uE001";
    const hold = (html) => `${mark}${tokens.push(html) - 1}${mark}`;
    const formatPlain = (part) => {
      let out = part;
      out = out.replace(/\\([*_~`|[\]\\])/g, (_, ch) => hold(ch));
      out = out.replace(/`([^`\n]+)`/g, (_, inner) => hold(`<code>${fillVarsHTML(inner, sampleVars)}</code>`));
      out = out.replace(/\*\*(.+?)\*\*/g, "<b>$1</b>");
      out = out.replace(/__(.+?)__/g, "<u>$1</u>");
      out = out.replace(/~~(.+?)~~/g, "<s>$1</s>");
      out = out.replace(/\|\|(.+?)\|\|/g, '<span class="tg-spoiler" title="Спойлер (наведите)">$1</span>');
      out = out.replace(/(^|[^\w*])\*([^*\n]+)\*(?!\*)/g, "$1<i>$2</i>");
      out = out.replace(/(^|[^\w_])_([^_\n]+)_(?!_)/g, "$1<i>$2</i>");
      return fillVarsHTML(out, sampleVars);
    };
    s = s.replace(/\\([*_~`|[\]\\])/g, (_, ch) => hold(ch));
    s = s.replace(/`([^`\n]+)`/g, (_, inner) => hold(`<code>${fillVarsHTML(inner, sampleVars)}</code>`));
    s = s.replace(/\[([^\]]+)\]\((https?:\/\/[^\s)]+|tg:\/\/[^\s)]+)\)/g, (_, label, href) => {
      const em = href.match(/^tg:\/\/emoji\?id=([0-9]{5,25})$/);
      if (em) {
        return hold(`<span class="tg-custom-emoji" title="TG Premium эмодзи ${em[1]}">${fillVarsHTML(label, sampleVars)}</span>`);
      }
      const safeLabel = formatPlain(label);
      return hold(`<a href="${href}" target="_blank" rel="noopener noreferrer">${safeLabel}</a>`);
    });
    s = formatPlain(s);
    const tokRe = new RegExp(`${mark}(\\d+)${mark}`, "g");
    // Unwrap up to 2 passes (e.g. escaped char or code token nested inside a link label).
    for (let pass = 0; pass < 2 && s.includes(mark); pass++) {
      s = s.replace(tokRe, (_, i) => tokens[Number(i)]);
    }
    return s;
  }

  function renderMarkdown(text, sampleVars) {
    if (!text || !text.trim()) return '<span class="muted">Текст не задан</span>';
    const lines = String(text).replace(/\r\n/g, "\n").split("\n");
    const out = [];
    for (let i = 0; i < lines.length; ) {
      const line = lines[i];
      if (/^ {0,3}```/.test(line)) {
        const block = [];
        let j = i + 1;
        while (j < lines.length && !/^ {0,3}```\s*$/.test(lines[j])) {
          block.push(lines[j++]);
        }
        out.push(`<pre>${fillVarsHTML(escHTML(block.join("\n")), sampleVars)}</pre>`);
        i = j + 1;
        continue;
      }
      if (/^ {0,3}> ?/.test(line)) {
        const q = [];
        while (i < lines.length && /^ {0,3}> ?/.test(lines[i])) {
          q.push(lines[i].replace(/^ {0,3}> ?/, ""));
          i++;
        }
        out.push(`<blockquote>${renderInline(q.join("\n"), sampleVars)}</blockquote>`);
        continue;
      }
      const hm = line.match(/^ {0,3}#{1,6}[ \t]+(.+)$/);
      if (hm) {
        out.push(`<b>${renderInline(hm[1], sampleVars)}</b>`);
        i++;
        continue;
      }
      out.push(renderInline(line, sampleVars));
      i++;
    }
    return out.join("\n");
  }

  // Shared app state accessors (populated by settings.js)
  let appCtx = {
    getView: () => null,
    getMenu: () => null,
    getSettings: () => null,
    getLibrary: () => [],
    getTestChat: () => 0,
    onDirty: () => {},
  };

  function bindApp(ctx) { appCtx = ctx; }

  // Reusable Tariff Chips component
  function tariffChips(selected, allTariffs, onChange) {
    const list = [...new Set([...(allTariffs || []), ...(selected || [])])];
    const box = el("div", { class: "chip-group" });
    if (!list.length) {
      box.append(el("span", { class: "muted small", text: "Тарифы появятся после подключения к API панели." }));
      return box;
    }
    let current = new Set(selected || []);
    const draw = () => {
      box.replaceChildren();
      for (const name of list) {
        const active = current.has(name);
        box.append(el("button", {
          type: "button",
          class: "chip" + (active ? " selected" : ""),
          text: (active ? "✓ " : "") + name,
          onclick: () => {
            if (current.has(name)) current.delete(name);
            else current.add(name);
            draw();
            onChange([...current]);
          },
        }));
      }
    };
    draw();
    return box;
  }

  // Reusable Emoji Picker Popover
  let activePopover = null;
  function closePopover() {
    if (activePopover) {
      activePopover.remove();
      activePopover = null;
    }
  }
  document.addEventListener("click", (ev) => {
    if (activePopover && !activePopover.contains(ev.target) && !ev.target.closest("[data-emoji-trigger]")) {
      closePopover();
    }
  });
  document.addEventListener("keydown", (ev) => {
    if (ev.key === "Escape" && activePopover) closePopover();
  });
  window.addEventListener("resize", () => { if (activePopover) closePopover(); });

  function emojiInput(value, onChange, placeholder = "ID эмодзи") {
    const input = el("input", {
      type: "text",
      inputmode: "numeric",
      spellcheck: "false",
      placeholder,
      value: value || "",
    });
    const validate = () => {
      const v = input.value.trim();
      input.classList.toggle("invalid", v !== "" && !EMOJI_ID_RE.test(v));
    };
    input.addEventListener("input", () => {
      validate();
      onChange(input.value.trim());
    });
    validate();

    const trigger = el("button", {
      type: "button",
      class: "btn small",
      "data-emoji-trigger": "1",
      title: "Выбрать из библиотеки эмодзи",
      text: "✨",
      onclick: (ev) => {
        ev.stopPropagation();
        closePopover();
        const lib = appCtx.getLibrary() || [];
        const pop = el("div", { class: "emoji-popover" });
        const search = el("input", { type: "text", placeholder: "Поиск по имени или ID…" });
        const listBox = el("div", { class: "emoji-grid" });
        const renderList = () => {
          const q = search.value.trim().toLowerCase();
          listBox.replaceChildren();
          const filtered = lib.filter((it) => !q || (it.name + " " + it.id + " " + (it.char || "")).toLowerCase().includes(q));
          if (!filtered.length) {
            listBox.append(el("p", { class: "empty small", text: lib.length ? "Ничего не найдено." : "Библиотека пуста — добавьте эмодзи во вкладке «Оформление и тексты»." }));
            return;
          }
          for (const it of filtered.slice(0, 60)) {
            listBox.append(el("button", {
              type: "button",
              class: "emoji-pick-row",
              onclick: () => {
                input.value = it.id;
                validate();
                onChange(it.id);
                closePopover();
              },
            }, el("span", { text: (it.char ? it.char + " " : "") + it.name }), el("code", { text: it.id.slice(-6) })));
          }
        };
        search.addEventListener("input", renderList);
        const clearBtn = el("button", {
          type: "button", class: "btn tiny danger", text: "Очистить",
          onclick: () => { input.value = ""; validate(); onChange(""); closePopover(); },
        });
        pop.append(el("div", { class: "row between" }, el("b", { text: "Библиотека эмодзи" }), clearBtn), el("div", { class: "gap-top-sm" }, search), listBox);
        pop.style.maxWidth = "calc(100vw - 24px)";
        document.body.append(pop);
        const rect = trigger.getBoundingClientRect();
        const popW = pop.offsetWidth || 320;
        const popH = pop.offsetHeight || 360;
        pop.style.left = Math.max(12, Math.min(window.innerWidth - popW - 12, rect.left - popW + rect.width)) + "px";
        pop.style.top = Math.max(12, Math.min(window.innerHeight - popH - 12, rect.bottom + 6)) + "px";
        activePopover = pop;
        renderList();
        search.focus();
      },
    });
    return el("div", { class: "emoji-input-wrap" }, input, trigger);
  }

  // Reusable Markdown Toolbar + Variable Chips
  function markdownToolbar(textarea, varKeys, onEdit) {
    const wrap = (before, after = before, placeholder = "текст") => {
      const start = textarea.selectionStart ?? textarea.value.length;
      const end = textarea.selectionEnd ?? start;
      const sel = textarea.value.slice(start, end) || placeholder;
      textarea.value = textarea.value.slice(0, start) + before + sel + after + textarea.value.slice(end);
      textarea.focus();
      textarea.setSelectionRange(start + before.length, start + before.length + sel.length);
      onEdit();
    };
    const tools = [
      ["B", "Жирный (**)", () => wrap("**")],
      ["I", "Курсив (*)", () => wrap("*")],
      ["U", "Подчёркнутый (__)", () => wrap("__")],
      ["S", "Зачёркнутый (~~)", () => wrap("~~")],
      ["Спойлер", "Спойлер (||)", () => wrap("||")],
      ["Код", "Моноширинный (`)", () => wrap("`")],
      ["Цитата", "Цитата (>)", () => wrap("> ", "", "текст цитаты")],
      ["Ссылка", "Ссылка [текст](https://)", () => wrap("[", "](https://example.com)", "текст")],
    ];
    const bar = el("div", { class: "md-toolbar" }, ...tools.map(([label, title, fn]) =>
      el("button", { type: "button", class: "md-btn", title, text: label, onclick: fn })));

    const vars = el("div", { class: "var-chips" });
    for (const k of varKeys || []) {
      const token = "{" + k + "}";
      vars.append(el("button", {
        type: "button",
        class: "var-chip",
        text: token,
        onclick: () => wrap(token, "", ""),
      }));
    }
    return el("div", {}, bar, varKeys && varKeys.length ? vars : null);
  }

  // Attachment helper
  function attachment(m) {
    return m.media || (m.photo ? { kind: "photo", source: m.photo } : null);
  }

  const PHOTO_PAGE_HOST_RE = /^https?:\/\/(?:www\.)?(?:ibb\.co\/|imgur\.com\/(?:a\/|gallery\/|[a-zA-Z0-9]+$)|prnt\.sc\/|postimg\.cc\/|yapx\.ru\/)/i;
  const NON_DIRECT_MEDIA_RE = /^https?:\/\/(?:www\.)?(?:t\.me\/|disk\.yandex\.|drive\.google\.com\/)/i;

  function mediaEditor(m, changed) {
    const cur = attachment(m);
    const kind = el("select", { "aria-label": "Тип вложения" }, el("option", { value: "", text: "Без вложения" }));
    for (const [k, label] of Object.entries(MEDIA_NAMES)) kind.append(el("option", { value: k, text: label }));
    kind.value = cur?.kind || "";
    const src = el("input", { type: "text", spellcheck: "false", placeholder: "Ссылка https://… или Telegram file_id", value: cur?.source || "" });
    src.hidden = !kind.value;
    const hint = el("small", { class: "muted" });
    const updateHint = () => {
      const v = src.value.trim();
      if (!kind.value || !v) {
        hint.hidden = true;
        return;
      }
      if (NON_DIRECT_MEDIA_RE.test(v)) {
        hint.hidden = false;
        hint.style.color = "var(--warn)";
        hint.textContent = "Эта ссылка ведёт на страницу сервиса, а не на файл — Telegram не сможет загрузить её напрямую. Лучше использовать прямую ссылку на картинку или Telegram file_id.";
      } else if (kind.value === "photo" && PHOTO_PAGE_HOST_RE.test(v)) {
        hint.hidden = false;
        hint.style.color = "";
        hint.textContent = "Если Telegram не сможет скачать картинку с фотохостинга напрямую, бот сам подгрузит её и закэширует в Telegram.";
      } else {
        hint.hidden = true;
      }
    };
    updateHint();
    const sync = () => {
      src.hidden = !kind.value;
      updateHint();
      delete m.photo;
      if (kind.value) m.media = { kind: kind.value, source: src.value.trim() };
      else delete m.media;
      changed();
    };
    kind.onchange = sync;
    src.oninput = sync;
    return el("div", { class: "field" }, el("label", { text: "Медиа-вложение (опционально)" }), el("div", { class: "row" }, kind, src), hint);
  }

  // Reusable Button Rows Editor (Mikan horizontal row geometry + swatches + collapsible conditions)
  function rowsEditor(rows, changed) {
    const box = el("div", { class: "btn-rows" });
    const blank = () => {
      const m = appCtx.getMenu();
      const hasScreens = !!(m && Array.isArray(m.screens) && m.screens.length > 0);
      return { label: "", do: hasScreens ? "screen" : "menu" };
    };
    const STATUS_LABELS = { "": "любой", none: "без подписки", active: "активная", expired: "истёкшая", disabled: "отключена" };
    const SUBS_LABELS = { "": "", one: "1 подписка", many: "2+ подписок" };
    const draw = () => {
      box.replaceChildren();
      const view = appCtx.getView() || {};
      const menu = appCtx.getMenu();
      const doings = view.doings || [];
      const tariffs = view.tariffs || [];
      if (!rows.length) box.append(el("p", { class: "empty small", text: "Кнопок пока нет." }));
      rows.forEach((row, ri) => {
        const cards = el("div", { class: "btn-row-cards" });
        row.forEach((b, bi) => {
          const label = el("input", { type: "text", class: "btn-label-input", maxlength: "40", placeholder: "Надпись кнопки", value: b.label || "" });
          const labelMany = el("input", { type: "text", maxlength: "40", placeholder: "При 2+ подписок (напр. Мои подписки)", title: "Отдельная надпись кнопки, если у пользователя 2+ подписок (поддерживает {subs_count})", value: b.label_many || "" });
          const what = el("select", { title: "Действие кнопки" });
          for (const d of doings) what.append(el("option", { value: d.key, text: d.name }));
          what.value = b.do || "menu";

          const to = el("select", { title: "Целевой раздел" });
          const fillTo = () => {
            to.replaceChildren(el("option", { value: "", text: "— выберите раздел —" }));
            for (const s of (menu && menu.screens) || []) to.append(el("option", { value: s.id, text: s.name || s.id }));
            to.value = b.to || "";
          };
          fillTo();

          const url = el("input", { type: "text", spellcheck: "false", placeholder: "https://… или {link}", value: b.url || "" });
          const status = el("select", { title: "Показывать при статусе" });
          for (const [val, txt] of [["", "Любой статус"], ["none", "Без подписки"], ["active", "Активная"], ["expired", "Истёкшая"], ["disabled", "Отключена"]]) {
            status.append(el("option", { value: val, text: txt }));
          }
          status.value = b.status || "";

          const subsCond = el("select", { title: "Показывать по количеству подписок" });
          for (const [val, txt] of [["", "Любое кол-во подписок"], ["one", "Только 1 подписка"], ["many", "2+ подписок"]]) {
            subsCond.append(el("option", { value: val, text: txt }));
          }
          subsCond.value = b.subs || "";

          const swatch = el("span", { class: "swatch " + (b.style || "") });
          const style = el("select", { title: "Цвет кнопки" });
          for (const s of view.styles || ["", "primary", "success", "danger"]) style.append(el("option", { value: s, text: STYLE_NAMES[s] || s }));
          style.value = b.style || "";

          const condSummary = el("summary", {});
          const condWrap = el("details", { class: "btn-cond" }, condSummary);
          const updateCondLabel = () => {
            const parts = [];
            if (b.status) parts.push(STATUS_LABELS[b.status] || b.status);
            if (b.subs) parts.push(SUBS_LABELS[b.subs] || b.subs);
            if (b.label_many && b.do !== "sub") parts.push("2+: " + b.label_many);
            if (b.tariffs && b.tariffs.length) parts.push(b.tariffs.join(", "));
            condSummary.textContent = parts.length ? "Условия: " + parts.join(" · ") : "Условия показа";
            condWrap.classList.toggle("has-cond", parts.length > 0);
          };

          const condInner = el("div", { class: "stack gap-top-sm" });
          const labelManySlot = el("div", {});
          const placeLabelMany = () => {
            const inline = b.do === "sub";
            labelManySlot.hidden = !inline;
            if (inline && labelMany.parentNode !== labelManySlot) {
              labelManySlot.append(labelMany);
            } else if (!inline && labelMany.parentNode !== condInner) {
              condInner.prepend(labelMany);
            }
          };

          const sync = (notify = true) => {
            b.label = label.value;
            if (labelMany.value.trim()) b.label_many = labelMany.value.trim(); else delete b.label_many;
            b.do = what.value;
            if (status.value) b.status = status.value; else delete b.status;
            if (subsCond.value) b.subs = subsCond.value; else delete b.subs;
            if (style.value) b.style = style.value; else delete b.style;
            swatch.className = "swatch " + (b.style || "");
            if (b.do === "screen" && to.value) b.to = to.value; else delete b.to;
            if (b.do === "url" && url.value.trim()) b.url = url.value.trim(); else delete b.url;
            to.hidden = b.do !== "screen";
            url.hidden = b.do !== "url";
            placeLabelMany();
            label.classList.toggle("invalid", !b.label.trim());
            to.classList.toggle("invalid", b.do === "screen" && !b.to);
            url.classList.toggle("invalid", b.do === "url" && b.url !== "{link}" && !/^(https|tg):\/\/\S+$/.test(b.url || ""));
            updateCondLabel();
            if (notify) changed();
          };

          const iconField = emojiInput(b.icon || "", (id) => {
            if (id) b.icon = id; else delete b.icon;
            changed();
          }, "Иконка (ID)");

          condInner.append(
            status,
            subsCond,
            tariffChips(b.tariffs || [], tariffs, (sel) => {
              if (sel.length) b.tariffs = sel; else delete b.tariffs;
              updateCondLabel();
              changed();
            }));
          condWrap.append(condInner);

          label.oninput = () => sync();
          labelMany.oninput = () => sync();
          url.oninput = () => sync();
          what.onchange = () => sync();
          to.onchange = () => sync();
          to.onfocus = () => { const cur = to.value; fillTo(); to.value = cur; };
          status.onchange = () => sync();
          subsCond.onchange = () => sync();
          style.onchange = () => sync();

          const moveLeft = bi > 0 ? el("button", {
            type: "button", class: "btn tiny", title: "Левее в ряду", text: "←",
            onclick: () => { row.splice(bi - 1, 0, row.splice(bi, 1)[0]); draw(); changed(); },
          }) : null;
          const delBtn = el("button", {
            type: "button", class: "btn tiny danger", title: "Удалить кнопку", text: "×",
            onclick: () => { row.splice(bi, 1); if (!row.length) rows.splice(ri, 1); draw(); changed(); },
          });

          cards.append(el("div", { class: "btn-card" },
            el("div", { class: "row" }, label, moveLeft, delBtn),
            labelManySlot,
            what, to, url,
            el("div", { class: "row" }, swatch, style),
            iconField,
            condWrap));
          sync(false);
        });

        const tools = el("div", { class: "row-tools" },
          row.length < 3 ? el("button", { type: "button", class: "btn tiny", title: "Добавить кнопку в этот ряд", text: "+", onclick: () => { row.push(blank()); draw(); changed(); } }) : null,
          ri > 0 ? el("button", { type: "button", class: "btn tiny", title: "Поднять ряд выше", text: "↑", onclick: () => { rows.splice(ri - 1, 0, rows.splice(ri, 1)[0]); draw(); changed(); } }) : null,
          ri < rows.length - 1 ? el("button", { type: "button", class: "btn tiny", title: "Опустить ряд ниже", text: "↓", onclick: () => { rows.splice(ri + 1, 0, rows.splice(ri, 1)[0]); draw(); changed(); } }) : null);
        box.append(el("div", { class: "btn-line" }, cards, tools));
      });
      if (rows.length < 10) {
        box.append(el("button", { type: "button", class: "btn small", style: "align-self:flex-start", text: "+ Добавить ряд кнопок", onclick: () => { rows.push([blank()]); draw(); changed(); } }));
      }
    };
    draw();
    return box;
  }

  // Reusable Telegram Preview Bubble (with optional interactive navigation & status/tariff filter)
  function tgPreview({ text, rows, media, sim, onNavigate, onSystemAction, extraRows, extraVars }) {
    const bubble = el("div", { class: "tg-bubble" });
    if (media) bubble.append(el("div", { class: "tg-media-tag", text: "📎 " + (MEDIA_NAMES[media.kind] || "Медиа") }));
    const body = el("div", { class: "tg-text" });
    const baseVars = sim && sim.sample ? {
      brand: (appCtx.getView()?.brand) || "Мой VPN",
      first_name: "Анна",
      name: "Основная",
      tariff: sim.tariff || ((appCtx.getView()?.tariffs || [])[0]) || "Стандарт",
      state: sim.status === "expired" ? "⛔️ Подписка закончилась" : "✅ Работает",
      term: sim.status === "expired" ? "истекла" : "до 12 янв 2027 · осталось 30 дней",
      until: "12 янв 2027",
      days: "30 дней",
      traffic: "12,4 ГБ, без лимита",
      used: "12,4 ГБ",
      limit: "без лимита",
      left: "без лимита",
      pools: "Белые списки 🚀: 1,2 ГБ из 5 ГБ",
      pool_name: "Белые списки 🚀",
      pool_traffic: "1,2 ГБ из 5 ГБ",
      pool_used: "1,2 ГБ",
      pool_limit: "5 ГБ",
      pool_left: "3,8 ГБ",
      reset: "1 фев",
      devices: "2 из 5",
      subs_count: sim.status === "none" ? "" : (sim.subs === "many" ? "3" : "1"),
      link: "https://sub.example/demo-token",
      tg_id: "123456789",
    } : null;
    const sampleVars = baseVars ? { ...baseVars, ...(extraVars || {}) } : (extraVars || null);
    body.innerHTML = renderMarkdown(text || "", sampleVars);
    bubble.append(body);

    const lib = appCtx.getLibrary() || [];
    const libMap = new Map(lib.map((x) => [x.id, x]));
    const stripEmoji = Boolean(appCtx.getSettings()?.look?.strip_emoji);
    const iconChar = (id) => {
      const found = libMap.get(id);
      return found && found.char ? found.char : "◆";
    };
    const displayLabel = (label, hasIcon) => {
      const raw = label || "…";
      if (!hasIcon || !stripEmoji || raw.startsWith("✓")) return raw;
      const stripped = raw.replace(/^[\p{Extended_Pictographic}\u2600-\u27BF\u2B00-\u2BFF\u2300-\u23FF\u2190-\u21FF\u200D\uFE0E\uFE0F\u20E3]+\s*/u, "");
      return stripped || raw;
    };

    const kb = el("div", { class: "tg-kb" });
    const allRows = [...(rows || []), ...(extraRows || [])];
    for (const r of allRows) {
      const line = el("div", { class: "tg-kb-row" });
      for (const b of r) {
        if (sim && sim.status) {
          if (b.status && b.status !== sim.status) continue;
          if (sim.status === "none" && (b.subs || ["sub", "devices", "connect", "copy", "qr", "renew", "traffic", "buy_device", "subs"].includes(b.do))) continue;
          if (b.tariffs && b.tariffs.length && sim.tariff && !b.tariffs.includes(sim.tariff)) continue;
        }
        if (sim && sim.subs) {
          if (sim.subs === "one" && (b.subs === "many" || b.do === "subs")) continue;
          if (sim.subs === "many" && b.subs === "one") continue;
        }
        const navScreen = Boolean(onNavigate && b.do === "screen" && b.to);
        const navSys = Boolean(!navScreen && onSystemAction && b.do && onSystemAction(b.do, true));
        const clickable = navScreen || navSys;
        const rawBtnLabel = (sim && sim.subs === "many" && b.label_many) ? b.label_many : b.label;
        const subCountSample = sim && sim.status === "none" ? "" : (sim && sim.subs === "many" ? "3" : "1");
        const resolvedBtnLabel = String(rawBtnLabel || "").replace(/\{subs_count\}/g, subCountSample);
        const btn = el("button", {
          type: "button",
          class: "tg-btn " + (b.style || "") + (clickable ? " clickable" : ""),
          title: navScreen ? "Нажмите, чтобы перейти в раздел «" + b.to + "»" : navSys ? "Нажмите, чтобы открыть системный экран" : (b.do || ""),
          onclick: navScreen ? () => onNavigate(b.to) : navSys ? () => onSystemAction(b.do, false) : null,
        }, b.icon ? el("span", { class: "tg-icon-dot", text: iconChar(b.icon) }) : null, displayLabel(resolvedBtnLabel, Boolean(b.icon)));
        line.append(btn);
      }
      if (line.childElementCount) kb.append(line);
    }
    return el("div", {}, bubble, kb.childElementCount ? kb : null);
  }

  // Update permanent sticky right column ("Как увидит подписчик")
  function setLivePreview({ subtitle, tip, text, rows, media, sim, simControls, onNavigate, onSystemAction, onBack, extraRows, extraVars }) {
    const stage = $("live-preview-stage");
    if (!stage) return;
    $("live-preview-sub").textContent = subtitle || "С примером данных";
    const backBtn = $("live-preview-back");
    if (onBack) {
      backBtn.hidden = false;
      backBtn.onclick = onBack;
    } else {
      backBtn.hidden = true;
      backBtn.onclick = null;
    }
    const simBox = $("live-preview-sim");
    const simOpts = $("live-preview-opts");
    if (simControls) {
      simBox.replaceChildren(...(Array.isArray(simControls) ? simControls : [simControls]));
      if (simOpts) simOpts.hidden = false;
    } else {
      simBox.replaceChildren();
      if (simOpts) simOpts.hidden = true;
    }
    stage.replaceChildren(tgPreview({ text, rows, media, sim, onNavigate, onSystemAction, extraRows, extraVars }));
    const tipNode = $("live-preview-tip");
    if (tipNode) {
      tipNode.textContent = tip || "";
      tipNode.hidden = !tip;
    }
  }

  // Reusable Message Editor (full-width in center column; live-updates the sticky right preview)
  function messageEditor(m, changed, varKeys, previewTitle = "Сообщение", opts = {}) {
    m.rows = m.rows || [];
    const ta = el("textarea", { rows: "5", spellcheck: "false", placeholder: "Введите текст сообщения…" });
    ta.value = m.text || "";
    const counter = el("small", { class: "muted" });

    const syncRightPreview = () => {
      setLivePreview({
        subtitle: previewTitle + " · с примером данных",
        tip: "Предпросмотр обновляется в реальном времени по мере ввода.",
        text: m.text,
        rows: m.rows,
        media: attachment(m),
        sim: { status: "", tariff: "", sample: true },
      });
    };

    const redraw = () => {
      const med = attachment(m);
      const max = med ? 1000 : 4000;
      const len = (m.text || "").length;
      counter.textContent = len + " / " + max;
      counter.style.color = len > max ? "var(--bad)" : "";
      syncRightPreview();
    };

    const edit = () => { redraw(); changed(); };
    ta.addEventListener("input", () => { m.text = ta.value; edit(); });
    ta.addEventListener("focus", syncRightPreview);

    const testBtn = el("button", { type: "button", class: "btn small", text: "Отправить себе" });
    const pvBtn = opts.hidePreviewBtn ? null : el("button", { type: "button", class: "btn small", text: "Показать в превью", onclick: syncRightPreview });
    const testStatus = el("small", { class: "muted" });
    testBtn.onclick = async () => {
      const chat = Number(appCtx.getTestChat());
      if (!chat) {
        testStatus.textContent = "Укажите свой Telegram ID во вкладке «Подключение».";
        return;
      }
      testBtn.disabled = true;
      testStatus.textContent = "Отправляю…";
      const r = await rpc("POST", "/test", { chat, message: m }, 40000);
      testBtn.disabled = false;
      testStatus.textContent = r.status === 200 ? "✅ Отправлено в Telegram." : failText(r);
    };

    const keys = varKeys || ((appCtx.getView()?.vars) || []).map((v) => v.key);
    const med = attachment(m);
    const max = med ? 1000 : 4000;
    counter.textContent = (m.text || "").length + " / " + max;

    return el("div", { class: "stack" },
      el("div", { class: "field" },
        el("div", { class: "row between" }, el("label", { text: "Текст сообщения" }), counter),
        markdownToolbar(ta, keys, () => { m.text = ta.value; edit(); }),
        ta),
      mediaEditor(m, edit),
      el("div", { class: "field" }, el("label", { text: "Кнопки под сообщением" }), rowsEditor(m.rows, edit)),
      el("div", { class: "row wrap" }, testBtn, pvBtn, testStatus));
  }

  function statsText(key) {
    const c = (appCtx.getView()?.stats || {})[key];
    if (!c || (!c.sent && !c.presses)) return "";
    let s = "отправлено: " + c.sent;
    if (c.unique_presses || c.presses) {
      s += " · уник. кликов: " + (c.unique_presses || 0) + " (всего " + (c.presses || 0) + ")";
    }
    return s;
  }

  return {
    $, clone, newID, el, rpc, failText, ago, fmtTime, showError, toast, copyText, ask,
    STYLE_NAMES, MEDIA_NAMES, EMOJI_ID_RE,
    renderMarkdown, bindApp, tariffChips, emojiInput, markdownToolbar,
    attachment, mediaEditor, rowsEditor, tgPreview, setLivePreview, messageEditor, statsText,
  };
})();
