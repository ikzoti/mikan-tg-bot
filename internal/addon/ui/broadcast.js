// Tab 3: Segmented Broadcasts with Tariff Chips, Live Estimate, and Instant Cancel.
"use strict";

window.BroadcastTab = (() => {
  const { $, el, rpc, failText, ago, fmtTime, ask, attachment, tariffChips, messageEditor, setLivePreview, statsText } = K;

  let view = null;
  let bc = null;
  let audience = "all";
  let selectedTariffs = [];
  let msg = { text: "", rows: [] };
  let msgMounted = false;
  let estTimer = null;
  let pollTimer = null;

  function isVisible() {
    const p = document.querySelector('[data-panel="broadcast"]');
    return !!(p && !p.hidden);
  }

  async function refreshEstimate() {
    const out = $("bc-estimate");
    if (!view) return;
    if (audience === "none") selectedTariffs = [];
    if (!selectedTariffs.length && bc && bc.counts && bc.counts[audience] != null) {
      out.textContent = bc.counts[audience] + " чел.";
      return;
    }
    out.textContent = "считаю…";
    const r = await rpc("POST", "/broadcast/estimate", { audience, tariffs: selectedTariffs }, 15000);
    if (r.status === 200) {
      out.textContent = r.body.count + " чел.";
    } else {
      out.textContent = "— (" + failText(r) + ")";
    }
  }

  function scheduleEstimate() {
    clearTimeout(estTimer);
    estTimer = setTimeout(refreshEstimate, 150);
  }

  function renderAudiences() {
    const box = $("bc-audiences");
    box.replaceChildren();
    const counts = (bc && bc.counts) || {};
    for (const a of (view && view.audiences) || []) {
      const cnt = counts[a.key];
      const card = el("button", {
        type: "button",
        class: "aud-card" + (a.key === audience ? " selected" : ""),
        onclick: () => {
          audience = a.key;
          if (audience === "none") selectedTariffs = [];
          renderAudiences();
          renderTariffFilter();
          scheduleEstimate();
        },
      },
        el("div", { class: "row between" }, el("b", { text: a.name }), el("span", { class: "badge accent", text: cnt != null ? String(cnt) : "—" })),
        el("div", { class: "muted small gap-top-sm", text: a.hint }));
      box.append(card);
    }
  }

  function renderTariffFilter() {
    const wrap = $("bc-tariffs-wrap");
    const box = $("bc-tariffs");
    wrap.hidden = audience === "none";
    box.replaceChildren(tariffChips(selectedTariffs, (view && view.tariffs) || [], (sel) => {
      selectedTariffs = sel;
      scheduleEstimate();
    }));
  }

  function renderJob() {
    const box = $("bc-job");
    box.replaceChildren();
    const j = bc && bc.job;
    const active = j && (j.state === "running" || j.state === "scheduled");
    $("bc-busy").hidden = !active;
    const startBtn = $("bc-start");
    const noHolder = !!(view && !view.holder);
    startBtn.disabled = !!active || !view || noHolder;
    startBtn.title = noHolder ? "Сначала нажмите «Отдать бота» в разделе «Аддоны» панели Mikan" : "";
    $("bc-holder-hint").hidden = !noHolder;
    clearTimeout(pollTimer);
    if (j && j.state === "running" && isVisible()) {
      pollTimer = setTimeout(() => { if (isVisible()) load(); }, 3000);
    }
    if (!j || !active) return;

    const done = (j.sent || 0) + (j.failed || 0) + (j.blocked || 0);
    const pct = j.total > 0 ? Math.min(100, Math.round((done / j.total) * 100)) : 0;
    const cancelBtn = el("button", {
      type: "button", class: "btn small danger", text: "Остановить немедленно",
      onclick: () => ask(cancelBtn, "Остановить рассылку прямо сейчас?", async () => {
        const r = await rpc("POST", "/broadcast/cancel", {}, 20000);
        if (r.status === 200) { bc = r.body; renderAll(); }
        else showBcError(failText(r));
      }, "Остановить"),
    });

    const label = j.state === "scheduled"
      ? "Запланирована на " + fmtTime(j.at)
      : `Идёт отправка: ${done} / ${j.total} (${pct}%)`;

    box.append(el("div", { class: "subcard" },
      el("div", { class: "row between wrap" },
        el("div", {},
          el("b", { text: label }),
          j.tariffs && j.tariffs.length ? el("span", { class: "badge accent", style: "margin-left:8px", text: "Тарифы: " + j.tariffs.join(", ") }) : null),
        cancelBtn),
      j.state === "running" ? el("div", { class: "progress-bar" }, el("div", { class: "progress-fill", style: "width:" + pct + "%" })) : null,
      el("div", { class: "muted small", text: `Доставлено: ${j.sent || 0} · Заблокировали: ${j.blocked || 0} · Ошибок: ${j.failed || 0}` })));
  }

  function renderHistory() {
    const box = $("bc-history");
    box.replaceChildren();
    const list = (bc && bc.history) || [];
    if (!list.length) {
      box.append(el("p", { class: "empty small", text: "Рассылок ещё не было." }));
      return;
    }
    const stateLabel = { done: ["Завершена", "good"], cancelled: ["Остановлена", "warn"] };
    for (const h of list) {
      const [sl, sc] = stateLabel[h.state] || [h.state, ""];
      const st = statsText("b." + h.id);
      box.append(el("div", { class: "subcard gap-top-sm" },
        el("div", { class: "row between wrap" },
          el("div", { class: "row wrap" },
            el("span", { class: "badge " + sc, text: sl }),
            el("span", { class: "badge", text: h.audience }),
            ...(h.tariffs || []).map((t) => el("span", { class: "badge accent", text: t }))),
          el("span", { class: "muted small", text: fmtTime(h.finished || h.created) })),
        el("p", { class: "small gap-top-sm", text: h.message?.text || "(медиа без текста)" }),
        el("div", { class: "muted small gap-top-sm", text: `Отправлено: ${h.sent}/${h.total} · Заблокировали: ${h.blocked} · Ошибок: ${h.failed}` + (st ? " · " + st : "") })));
    }
  }

  function showBcError(txt) {
    const e = $("bc-error");
    e.textContent = txt || "";
    e.hidden = !txt;
  }

  function renderAll(withEstimate = true) {
    renderAudiences();
    renderTariffFilter();
    renderJob();
    renderHistory();
    if (withEstimate && isVisible()) scheduleEstimate();
  }

  async function load() {
    const r = await rpc("GET", "/broadcast", undefined, 20000);
    if (r.status === 200) {
      bc = r.body;
      showBcError("");
      renderAll();
    } else {
      showBcError(failText(r));
    }
  }

  function init() {
    $("bc-refresh").onclick = () => load();
    $("bc-when").onchange = () => { $("bc-at").hidden = $("bc-when").value !== "at"; };

    $("bc-start").onclick = () => {
      if (!(msg.text && msg.text.trim()) && !attachment(msg)) {
        showBcError("Введите текст рассылки или добавьте медиа-вложение.");
        return;
      }
      const payload = { audience, tariffs: selectedTariffs, message: msg };
      if ($("bc-when").value === "at") {
        const ts = Date.parse($("bc-at").value);
        if (!ts || ts < Date.now() + 60000) {
          showBcError("Укажите время запуска как минимум на 1 минуту вперёд.");
          return;
        }
        payload.at = Math.floor(ts / 1000);
      }
      ask($("bc-start"), "Запустить рассылку (" + $("bc-estimate").textContent + ")?", async () => {
        showBcError("");
        $("bc-start").disabled = true;
        const r = await rpc("POST", "/broadcast", payload, 30000);
        if (r.status === 200) {
          bc = r.body;
          renderAll();
        } else {
          showBcError(failText(r));
          $("bc-start").disabled = false;
        }
      }, "Отправить");
    };

    $("ids-add").onclick = async () => {
      const raw = $("ids-text").value;
      const ids = [...new Set((raw.match(/\b\d{5,15}\b/g) || []).map(Number).filter((n) => n > 0))];
      if (!ids.length) {
        $("ids-state").textContent = "Не найдено ни одного Telegram ID.";
        return;
      }
      $("ids-add").disabled = true;
      let totalAdded = 0;
      for (let i = 0; i < ids.length; i += 10000) {
        const chunk = ids.slice(i, i + 10000);
        const r = await rpc("POST", "/chats/import", { ids: chunk }, 30000);
        if (r.status !== 200) {
          $("ids-state").textContent = failText(r);
          $("ids-add").disabled = false;
          return;
        }
        totalAdded += r.body.added || 0;
      }
      $("ids-state").textContent = `Готово: обработано ${ids.length}, добавлено новых: ${totalAdded}.`;
      $("ids-text").value = "";
      $("ids-add").disabled = false;
      load();
    };
  }

  function syncPreview() {
    setLivePreview({
      subtitle: "Рассылка · с примером данных",
      tip: "Предпросмотр сообщения рассылки.",
      text: msg.text,
      rows: msg.rows,
      media: attachment(msg),
      sim: { status: "", tariff: "", sample: true },
    });
  }

  function applyView(v) {
    view = v;
    if (v.chats) {
      $("chats-summary").textContent = `Известно чатов: ${v.chats.total} (заблокировали бота: ${v.chats.blocked}).`;
    }
    if (!msgMounted) {
      msgMounted = true;
      $("bc-msg").replaceChildren(messageEditor(msg, () => {}, null, "Рассылка", { hidePreviewBtn: true }));
    }
    renderAll(isVisible());
  }

  return { init, applyView, load, syncPreview };
})();
