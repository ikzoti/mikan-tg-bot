package tgbot

import (
	"context"
	"errors"
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"

	"mikanbot/internal/billing"
	"mikanbot/internal/db"
	"mikanbot/internal/domain"
	"mikanbot/internal/tgate"
)

func copyQRLabels(lang string) (string, string) {
	if lang == "en" {
		return "Copy link", "QR code"
	}
	return "Скопировать ссылку", "QR-код"
}

func (b *Bot) menuSupport(ctx context.Context, cfg Config) string {
	for _, btn := range cfg.Buttons {
		if btn.Action == "support" && tgate.SafeURL(btn.URL) {
			return btn.URL
		}
	}
	return b.supportURL(ctx)
}

func (b *Bot) screen(ctx context.Context, cfg Config, chat int64, data, notice string) menuPage {
	w := wordsFor(cfg.Lang)
	cmd, arg, _ := strings.Cut(data, ":")
	switch {
	case cmd == "gc":
		if !b.passes(ctx, cfg, chat, true) {
			return textPage(b.gateScreen(ctx, cfg, w, w.channelNotYet))
		}
		cmd = "m"
	case !ungated[cmd] && !b.passes(ctx, cfg, chat, false):
		return textPage(b.gateScreen(ctx, cfg, w, notice))
	}
	list, u, ok := b.subs(ctx, chat)
	if page, shown := b.treeFor(ctx, cfg, w, chat, cmd, arg, notice, subsOf{list: list, u: u, ok: ok}); shown {
		return page
	}
	switch cmd {
	case "b", "tn", "pn":
		if b.canBuyNew(ctx) {
			home := []tgate.Button{{Text: w.back, CallbackData: "m"}}
			switch cmd {
			case "b":
				t, kb := b.shopList(ctx, cfg.Lang, w, w.buyTitle, "tn", notice, home)
				return b.screenPage("shop", t, kb)
			case "tn":
				t, kb := b.shopTariff(ctx, cfg.Lang, w, arg, "tn", "pn", shopBack(w, "tn", arg, "b"))
				return b.screenPage("tariff", t, kb)
			case "pn":
				id, _, _ := strings.Cut(arg, ":")
				return textPage(b.shopInvoice(ctx, cfg.Lang, w, chat, 0, arg, []tgate.Button{{Text: w.back, CallbackData: "tn:" + id}}))
			}
		}
	case "tr":
		return textPage(b.takeTrial(ctx, cfg.Lang, w, chat))
	case "tp":
		return textPage(b.trialInvoice(ctx, w, chat, arg))
	case "fp":
		return textPage(b.takeFree(ctx, cfg, w, chat))
	}
	if !ok {
		if page, shown := b.treeFor(ctx, cfg, w, chat, "m", "", notice, subsOf{list: list, u: u, ok: ok}); shown {
			return page
		}
		return textPage(b.welcome(ctx, cfg, w, chat, notice))
	}
	now := b.d.Now()
	var cachedVars map[string]string
	getVars := func() map[string]string {
		if cachedVars == nil {
			cachedVars = b.vars(ctx, w, u, now)
		}
		return cachedVars
	}
	back := []tgate.Button{{Text: w.back, CallbackData: "m"}}
	withNotice := func(s string) string {
		if notice != "" {
			return html.EscapeString(notice) + "\n\n" + s
		}
		return s
	}
	switch cmd {
	case "t":
		t, kb := b.shopTariff(ctx, cfg.Lang, w, arg, "t", "py", shopBack(w, "t", arg, "r"))
		return b.screenPage("tariff", t, kb)
	case "py":
		id, _, _ := strings.Cut(arg, ":")
		return textPage(b.shopInvoice(ctx, cfg.Lang, w, chat, u.ID, arg, []tgate.Button{{Text: w.back, CallbackData: "t:" + id}}))
	case "s":
		vars := getVars()
		many := len(list) > 1
		vars["subs_count"] = strconv.Itoa(len(list))
		rawPools := b.poolsOf(ctx, u.ID)
		newLink, linkLine := b.reissueRow(ctx, w, u)
		var lines []string
		if text, ok := b.subScreenTextWithPools(ctx, w, u.ID, vars, linkLine, many, rawPools); ok {
			lines = []string{text}
		} else {
			lines = []string{"<b>" + html.EscapeString(fmt.Sprintf(w.subTitle, u.Name)) + "</b>", html.EscapeString(vars["state"]), "",
				"📅 " + html.EscapeString(vars["term"]), "📦 " + html.EscapeString(vars["traffic"])}
			for _, p := range rawPools {
				lines = append(lines, "📦 "+html.EscapeString(formatPoolLine(w, p)))
			}
			if r := vars["reset"]; r != "" {
				lines = append(lines, html.EscapeString(fmt.Sprintf(w.resets, r)))
			}
			lines = append(lines, "📱 "+html.EscapeString(vars["devices"]))
			if linkLine != "" {
				lines = append(lines, linkLine)
			}
		}
		rows := [][]tgate.Button{}
		if b.subsInSub() && many {
			rows = append(rows, subSwitchRows(list, u.ID, "su:", 2)...)
		}
		if offers := b.packageOffers(ctx, u.ID); len(offers) > 0 {
			rows = append(rows, []tgate.Button{{Text: w.buyTraffic, CallbackData: "x"}})
		}
		if !b.hideBuyDeviceSub() {
			if _, _, ok := b.deviceOffer(ctx, u.ID); ok {
				rows = append(rows, []tgate.Button{{Text: w.buyDevice, CallbackData: "e"}})
			}
		}
		if newLink != nil {
			rows = append(rows, []tgate.Button{*newLink})
		}
		rows = append(rows, []tgate.Button{{Text: w.removeSub, CallbackData: "rm"}})
		mediaKey := "sub"
		if many && b.screenMedia("sub_many") != nil {
			mediaKey = "sub_many"
		}
		return b.screenPage(mediaKey, withNotice(strings.Join(lines, "\n")), &tgate.Keyboard{InlineKeyboard: append(rows, back)})
	case "rm":
		return textPage(withNotice(html.EscapeString(fmt.Sprintf(w.confirmRemove, u.Name))), &tgate.Keyboard{InlineKeyboard: [][]tgate.Button{
			{{Text: w.yesRemove, CallbackData: "rd:" + strconv.FormatInt(u.ID, 10)}, {Text: w.cancel, CallbackData: "s"}}}})
	case "rl":
		text, kb, ok := b.reissueConfirm(ctx, w, u)
		if !ok {
			return b.screen(ctx, cfg, chat, "s", text)
		}
		return textPage(withNotice(text), kb)
	case "x", "xk", "xp":
		t, kb := b.trafficShop(ctx, cfg.Lang, w, chat, u, cmd, arg, notice)
		if cmd == "x" {
			return b.screenPage("traffic", t, kb)
		}
		return textPage(t, kb)
	case "e", "ep":
		t, kb := b.extraDevice(ctx, w, chat, u, cmd, arg, notice)
		if cmd == "e" {
			return b.screenPage("device", t, kb)
		}
		return textPage(t, kb)
	case "d", "dc", "dp":
		id, _ := strconv.ParseInt(arg, 10, 64)
		t, kb := b.devices(ctx, w, u, cmd, id, notice, now)
		if cmd == "d" || cmd == "dp" {
			return b.screenPage("devices", t, kb)
		}
		return textPage(t, kb)
	case "qr":
		vars := getVars()
		if canQR(vars["link"]) {
			return menuPage{qr: vars["link"], kb: &tgate.Keyboard{InlineKeyboard: [][]tgate.Button{{{Text: w.back, CallbackData: "c"}}}}}
		}
		fallthrough
	case "c":
		vars := getVars()
		text := "<b>" + html.EscapeString(w.connectTitle) + "</b>\n\n" + fmt.Sprintf(w.connectText, html.EscapeString(vars["link"]))
		if t, ok := b.connectTextWithLink(ctx, u, vars["link"]); ok {
			text = t
		}
		rows := [][]tgate.Button{}
		copyLabel, qrLabel := copyQRLabels(cfg.Lang)
		if canCopy(vars["link"]) {
			rows = append(rows, []tgate.Button{{Text: copyLabel, CopyText: &tgate.CopyText{Text: vars["link"]}}})
		}
		if canQR(vars["link"]) {
			rows = append(rows, []tgate.Button{{Text: qrLabel, CallbackData: "qr"}})
		}
		if btn, ok := b.pageButton(ctx, cfg, w, w.openPage); ok {
			rows = append(rows, []tgate.Button{btn})
		}
		return b.screenPage("connect", withNotice(text), &tgate.Keyboard{InlineKeyboard: append(rows, back)})
	case "r":
		if offers, _ := b.offers(ctx); len(offers) > 0 {
			text, kb := b.shopListWithOffers(ctx, cfg.Lang, w, fmt.Sprintf(w.renewTitle, u.Name), "t", notice, nil, offers)
			if sup := b.menuSupport(ctx, cfg); sup != "" {
				kb.InlineKeyboard = append(kb.InlineKeyboard, []tgate.Button{{Text: labelOf(cfg, "support", w.support), URL: sup}})
			}
			kb.InlineKeyboard = append(kb.InlineKeyboard, back)
			return b.screenPage("shop", text, kb)
		}
		rows := [][]tgate.Button{}
		if sup := b.menuSupport(ctx, cfg); sup != "" {
			rows = append(rows, []tgate.Button{{Text: labelOf(cfg, "support", w.support), URL: sup}})
		}
		return b.screenPage("shop", withNotice(render(pick(cfg.Texts.Renew, w.renew), getVars())), &tgate.Keyboard{InlineKeyboard: append(rows, back)})
	case "p":
		for _, btn := range cfg.Buttons {
			if btn.On && btn.Action == "page" && btn.ID == arg {
				return textPage(withNotice(render(btn.Text, getVars())), &tgate.Keyboard{InlineKeyboard: [][]tgate.Button{back}})
			}
		}
	case "w":
		if b.subsInSub() {
			return b.screen(ctx, cfg, chat, "s", notice)
		}
		rows := subSwitchRows(list, u.ID, "u:", 1)
		text := html.EscapeString(w.switchTitle)
		if t, ok := b.subsScreenText(ctx, w, chat, list, u, now); ok {
			text = t
		}
		return b.screenPage("subs", withNotice(text), &tgate.Keyboard{InlineKeyboard: append(rows, back)})
	}
	if page, shown := b.treeFor(ctx, cfg, w, chat, "m", "", notice, subsOf{list: list, u: u, ok: ok}); shown {
		return page
	}
	return textPage(withNotice(render(pick(cfg.Texts.Main, w.main), getVars())), b.menu(ctx, cfg, w, chat, len(list)))
}

func (b *Bot) welcome(ctx context.Context, cfg Config, w *words, chat int64, notice string) (string, *tgate.Keyboard) {
	brand := b.brand(ctx)
	text := render(pick(cfg.Texts.Welcome, w.welcome), map[string]string{"brand": brand})
	if notice != "" {
		text = html.EscapeString(notice) + "\n\n" + text
	}
	var rows [][]tgate.Button
	shop := b.d.Backend.Shop()
	if o, _, ok := shop.TrialOffer(ctx, chat); ok {
		rows = append(rows, []tgate.Button{{Text: fmt.Sprintf(w.trialPaid, w.cheapest(billing.Offer{Stars: o.Stars, Rub: o.Rub})), CallbackData: "tr"}})
	} else if shop.TrialOpen(ctx, chat) {
		rows = append(rows, []tgate.Button{{Text: w.trial, CallbackData: "tr"}})
	}
	if btn, ok := b.freeButton(ctx, cfg, w, chat); ok {
		rows = append(rows, []tgate.Button{btn})
	}
	if b.canBuyNew(ctx) {
		rows = append(rows, []tgate.Button{{Text: w.buy, CallbackData: "b"}})
	}
	if sup := b.menuSupport(ctx, cfg); sup != "" {
		rows = append(rows, []tgate.Button{{Text: labelOf(cfg, "support", w.support), URL: sup}})
	}
	if rows == nil {
		return text, nil
	}
	return text, &tgate.Keyboard{InlineKeyboard: rows}
}

func (b *Bot) menu(ctx context.Context, cfg Config, w *words, chat int64, subs int) *tgate.Keyboard {
	var rows [][]tgate.Button
	for _, mb := range cfg.Buttons {
		if !mb.On {
			continue
		}
		var btn tgate.Button
		switch mb.Action {
		case "sub":
			btn = tgate.Button{Text: mb.Label, CallbackData: "s"}
		case "devices":
			btn = tgate.Button{Text: mb.Label, CallbackData: "d"}
		case "connect":
			btn = tgate.Button{Text: mb.Label, CallbackData: "c"}
		case "renew":
			btn = tgate.Button{Text: mb.Label, CallbackData: "r"}
		case "support":
			sup := b.menuSupport(ctx, cfg)
			if sup == "" {
				continue
			}
			btn = tgate.Button{Text: mb.Label, URL: sup}
		case "app":
			var ok bool
			if btn, ok = b.pageButton(ctx, cfg, w, mb.Label); !ok {
				continue
			}
		case "url":
			btn = tgate.Button{Text: mb.Label, URL: mb.URL}
		case "page":
			btn = tgate.Button{Text: mb.Label, CallbackData: "p:" + mb.ID}
		default:
			continue
		}
		if mb.Row && len(rows) > 0 && len(rows[len(rows)-1]) < 3 {
			rows[len(rows)-1] = append(rows[len(rows)-1], btn)
		} else {
			rows = append(rows, []tgate.Button{btn})
		}
	}
	if btn, ok := b.freeButton(ctx, cfg, w, chat); ok {
		rows = append(rows, []tgate.Button{btn})
	}
	if u := b.miniAppURL(ctx, cfg); u != "" && cfg.PromoButton {
		rows = append(rows, []tgate.Button{{Text: w.promo, WebApp: &tgate.WebApp{URL: u + "#promocodes"}}})
	}
	if subs > 1 && !b.subsInSub() {
		rows = append(rows, []tgate.Button{{Text: fmt.Sprintf("%s (%d)", w.subscriptions, subs), CallbackData: "w"}})
	}
	return &tgate.Keyboard{InlineKeyboard: rows}
}

func (b *Bot) pageButton(ctx context.Context, cfg Config, w *words, label string) (tgate.Button, bool) {
	if u := b.miniAppURL(ctx, cfg); u != "" {
		return tgate.Button{Text: label, WebApp: &tgate.WebApp{URL: u}}, true
	}
	return tgate.Button{}, false
}

const devicesPerPage = 10

func (b *Bot) formatDevicesLabel(w *words, u db.User, count int64) string {
	devices := strconv.FormatInt(count, 10)
	switch {
	case u.DeviceLimit.Valid && !domain.BindsDevices(u.DeviceMode):
		return fmt.Sprintf(linkWordsFor(w).onlineLimit, strconv.FormatInt(u.DeviceLimit.Int64, 10))
	case u.DeviceLimit.Valid:
		return fmt.Sprintf(w.trafficOf, devices, strconv.FormatInt(u.DeviceLimit.Int64, 10))
	}
	return devices
}

func (b *Bot) devices(ctx context.Context, w *words, u db.User, cmd string, id int64, notice string, now time.Time) (string, *tgate.Keyboard) {
	back := []tgate.Button{{Text: w.back, CallbackData: "m"}}
	binding := b.d.Backend.DeviceBinding(ctx)
	count, _ := b.d.Backend.DeviceCount(ctx, u.ID)
	devLabel := b.formatDevicesLabel(w, u, count)
	head := "<b>" + html.EscapeString(w.devicesTitle) + "</b> · " + html.EscapeString(devLabel)
	if !binding {
		limit := "∞"
		if u.DeviceLimit.Valid {
			limit = strconv.FormatInt(u.DeviceLimit.Int64, 10)
		}
		return head + "\n\n" + html.EscapeString(fmt.Sprintf(w.devicesOff, limit)), &tgate.Keyboard{InlineKeyboard: [][]tgate.Button{back}}
	}
	devs, err := b.d.Backend.Devices(ctx, u.ID)
	if err != nil {
		devs = nil
	}
	used, err := b.d.Backend.DeviceTraffic(ctx, u.ID)
	if err != nil {
		used = map[int64]int64{}
	}
	name := func(d db.BoundDevice) string { return deviceName(w, d) }
	rules, err := b.d.Backend.UnbindState(ctx, u.ID)
	if err != nil {
		b.d.Log.Warn("telegram: unbind rules", "err", err)
	}
	waiting := !rules.Next.IsZero() || rules.Rules.Off
	if cmd == "dc" && !waiting {
		for _, d := range devs {
			if d.ID == id {
				text := html.EscapeString(fmt.Sprintf(w.confirmUnbind, name(d)))
				switch r := rules.Rules.ReturnHours; {
				case d.Hwid == "":
				case r == domain.ReturnNever:
					text += "\n\n" + html.EscapeString(w.confirmNever)
				case r > 0:
					text += "\n\n" + html.EscapeString(fmt.Sprintf(w.confirmReturn, w.span(r)))
				}
				return text, &tgate.Keyboard{InlineKeyboard: [][]tgate.Button{
					{{Text: w.yesUnbind, CallbackData: "du:" + strconv.FormatInt(id, 10)}, {Text: w.cancel, CallbackData: "d"}}}}
			}
		}
	}
	// Paginate device list so DeviceModeOnline / large device counts never hit Telegram's 4096-char / 100-button limits.
	pageIdx := 0
	if cmd == "dp" && id > 0 {
		pageIdx = int(id)
	}
	totalPages := max(1, (len(devs)+devicesPerPage-1)/devicesPerPage)
	if pageIdx >= totalPages {
		pageIdx = totalPages - 1
	}
	start := pageIdx * devicesPerPage
	end := min(len(devs), start+devicesPerPage)
	pageDevs := devs[start:end]

	lines := []string{head, ""}
	switch {
	case notice != "":
		lines = append([]string{html.EscapeString(notice), ""}, lines...)
	case !rules.Next.IsZero() && len(devs) > 0:
		lines = append([]string{"<b>" + html.EscapeString(fmt.Sprintf(w.wait, b.when(w, rules.Next))) + "</b>", ""}, lines...)
	}
	rows := [][]tgate.Button{}
	if len(devs) == 0 {
		lines = append(lines, html.EscapeString(w.devicesNone))
	}
	for i, d := range pageDevs {
		meta := []string{}
		if d.Name != "" && d.Model != "" {
			meta = append(meta, d.Model)
		}
		if d.Hwid != "" && d.Model != "" && d.Os != "" {
			meta = append(meta, strings.TrimSpace(d.Os+" "+d.OsVersion))
		}
		if app, _, _ := strings.Cut(strings.TrimSpace(d.App), " "); app != "" {
			meta = append(meta, strings.Replace(app, "/", " ", 1))
		}
		if n := used[d.ID]; n > 0 {
			meta = append(meta, w.bytes(n))
		}
		meta = append(meta, w.ago(time.Unix(d.LastSeen, 0), now))
		lines = append(lines, fmt.Sprintf("%d. %s — %s", start+i+1, html.EscapeString(name(d)), html.EscapeString(strings.Join(meta, " · "))))
		if !waiting {
			rows = append(rows, []tgate.Button{{Text: "❌ " + name(d), CallbackData: "dc:" + strconv.FormatInt(d.ID, 10)}})
		}
	}
	if totalPages > 1 {
		var nav []tgate.Button
		if pageIdx > 0 {
			nav = append(nav, tgate.Button{Text: "‹ " + strconv.Itoa(pageIdx) + "/" + strconv.Itoa(totalPages), CallbackData: "dp:" + strconv.Itoa(pageIdx-1)})
		}
		if pageIdx+1 < totalPages {
			nav = append(nav, tgate.Button{Text: strconv.Itoa(pageIdx+2) + "/" + strconv.Itoa(totalPages) + " ›", CallbackData: "dp:" + strconv.Itoa(pageIdx+1)})
		}
		if len(nav) > 0 {
			rows = append(rows, nav)
		}
	}
	if len(devs) > 0 {
		note := []string{w.devicesNote}
		if !domain.BindsDevices(u.DeviceMode) {
			note = append(note, linkWordsFor(w).onlineNote)
		}
		switch r := rules.Rules.ReturnHours; {
		case rules.Rules.Off:
			note = append(note, w.unbindOff)
		case r == domain.ReturnNever:
			note = append(note, w.returnNever)
		case r > 0:
			note = append(note, fmt.Sprintf(w.returnNote, w.span(r)))
		}
		if left := rules.Left(); left >= 0 && !waiting {
			note = append(note[:1], append([]string{fmt.Sprintf(w.unbindLeft, left, rules.Rules.Limit, w.period(rules.Rules.Days))}, note[1:]...)...)
		}
		lines = append(lines, "", html.EscapeString(strings.Join(note, " ")))
	}
	if !b.hideBuyDeviceDevs() {
		if _, _, ok := b.deviceOffer(ctx, u.ID); ok {
			rows = append(rows, []tgate.Button{{Text: w.buyDevice, CallbackData: "e:d"}})
		}
	}
	if text, ok := b.devicesTextWithCount(ctx, w, u, pageDevs, start, len(devs), devLabel, used, rules, waiting, notice, now); ok {
		return text, &tgate.Keyboard{InlineKeyboard: append(rows, back)}
	}
	return strings.Join(lines, "\n"), &tgate.Keyboard{InlineKeyboard: append(rows, back)}
}

func deviceName(w *words, d db.BoundDevice) string {
	switch {
	case d.Name != "":
		return d.Name
	case d.Hwid == "":
		return w.sharedPlace
	case d.Model != "":
		return d.Model
	case d.Os != "":
		return strings.TrimSpace(d.Os + " " + d.OsVersion)
	}
	return w.device
}

func (b *Bot) act(ctx context.Context, cfg Config, chat int64, data string) (screen, notice string) {
	cmd, arg, _ := strings.Cut(data, ":")
	id, _ := strconv.ParseInt(arg, 10, 64)
	// Enforce channel gate before running mutating actions (except ungated payment flows xu/ru).
	switch cmd {
	case "du", "rn", "rd", "u", "su":
		if !b.passes(ctx, cfg, chat, false) {
			return "m", ""
		}
	}
	switch cmd {
	case "du":
		w := wordsFor(cfg.Lang)
		_, u, ok := b.subs(ctx, chat)
		if !ok {
			return "m", ""
		}
		devs, _ := b.d.Backend.Devices(ctx, u.ID)
		for _, d := range devs {
			if d.ID != id {
				continue
			}
			err := b.d.Backend.Unbind(ctx, u.ID, id)
			switch {
			case err == nil:
				b.d.Log.Info("telegram: subscriber unbound a device", "user", u.ID, "device", id)
				return "d", fmt.Sprintf(w.unbound, deviceName(w, d))
			case errors.Is(err, domain.ErrUnbindCooldown):
				st, err := b.d.Backend.UnbindState(ctx, u.ID)
				if err != nil || st.Next.IsZero() {
					return "d", w.unbindFailed
				}
				return "d", fmt.Sprintf(w.wait, b.when(w, st.Next))
			case errors.Is(err, domain.ErrNotFound):
				return "d", ""
			case errors.Is(err, domain.ErrUnbindOff):
				return "d", w.unbindOff
			default:
				b.d.Log.Warn("telegram: device not unbound", "user", u.ID, "device", id, "err", err)
				return "d", w.unbindFailed
			}
		}
		return "d", ""
	case "rn":
		return b.reissueAct(ctx, cfg.Lang, chat, id)
	case "u", "xu", "su", "ru":
		list, _, _ := b.subs(ctx, chat)
		for _, s := range list {
			if s.ID == id {
				_ = b.d.Backend.SetCurrent(ctx, chat, id)
				switch cmd {
				case "xu":
					return "x", ""
				case "su":
					return "s", ""
				case "ru":
					return "r", ""
				}
			}
		}
		return "m", ""
	case "rd":
		w := wordsFor(cfg.Lang)
		list, _, _ := b.subs(ctx, chat)
		for _, s := range list {
			if s.ID != id {
				continue
			}
			if err := b.d.Backend.Unlink(ctx, id); err != nil {
				b.d.Log.Warn("telegram: remove subscription", "user", id, "err", err)
				return "s", ""
			}
			b.d.Log.Info("telegram: subscription removed from account", "user", id)
			return "m", fmt.Sprintf(w.removed, s.Name)
		}
		return "m", ""
	}
	return data, ""
}

func subSwitchRows(list []db.User, currentID int64, prefix string, perRow int) [][]tgate.Button {
	if perRow < 1 {
		perRow = 1
	}
	rows := make([][]tgate.Button, 0, (len(list)+perRow-1)/perRow)
	var row []tgate.Button
	for _, s := range list {
		label := s.Name
		if s.ID == currentID {
			label += " ✓"
		}
		row = append(row, tgate.Button{Text: label, CallbackData: prefix + strconv.FormatInt(s.ID, 10)})
		if len(row) >= perRow {
			rows = append(rows, row)
			row = nil
		}
	}
	if len(row) > 0 {
		rows = append(rows, row)
	}
	return rows
}

func (b *Bot) when(w *words, t time.Time) string {
	if t.IsZero() {
		return w.justNow
	}
	return w.shortDate(t) + " " + t.Format("15:04") + " UTC"
}

func (b *Bot) vars(ctx context.Context, w *words, u db.User, now time.Time) map[string]string {
	grants, err := b.d.Backend.GrantsLeft(ctx, u.ID, now)
	if err != nil {
		b.d.Log.Warn("telegram: traffic packages", "err", err)
	}
	extra := grants.Main(u.ID)
	state := domain.State(u, extra, now)
	v := map[string]string{"name": u.Name, "brand": b.brand(ctx), "until": w.forever, "days": "—", "term": w.forever, "reset": ""}
	switch state {
	case domain.StateActive:
		v["state"] = w.stateActive
	case domain.StateExpiring:
		v["state"] = w.stateExpiring
	case domain.StateLimited:
		v["state"] = w.stateLimited
	case domain.StateExpired:
		v["state"] = w.stateExpired
	default:
		v["state"] = w.stateOff
	}
	if u.ExpiresAt.Valid {
		exp := time.Unix(u.ExpiresAt.Int64, 0).UTC()
		left := int((exp.Sub(now) + 24*time.Hour - time.Second) / (24 * time.Hour))
		v["until"] = w.date(exp)
		v["days"] = w.days(max(0, left))
		v["term"] = fmt.Sprintf(w.termUntil, v["until"], v["days"])
	}
	used := u.UsedUp + u.UsedDown
	v["used"] = w.bytes(used)
	if u.TrafficLimit.Valid {
		v["limit"] = w.bytes(u.TrafficLimit.Int64)
		v["left"] = w.bytes(domain.TrafficLeft(u.TrafficLimit, used, extra))
		v["traffic"] = fmt.Sprintf(w.trafficOf, v["used"], w.withPackages(u.TrafficLimit.Int64, extra))
	} else {
		v["limit"], v["left"] = w.noLimit, w.noLimit
		v["traffic"] = fmt.Sprintf(w.trafficNoLimit, v["used"])
	}
	if t, ok := domain.NextReset(u, now); ok {
		v["reset"] = w.shortDate(t)
	}
	n, _ := b.d.Backend.DeviceCount(ctx, u.ID)
	v["devices"] = strconv.FormatInt(n, 10)
	switch {
	case u.DeviceLimit.Valid && !domain.BindsDevices(u.DeviceMode):
		v["devices"] = fmt.Sprintf(linkWordsFor(w).onlineLimit, strconv.FormatInt(u.DeviceLimit.Int64, 10))
	case u.DeviceLimit.Valid:
		v["devices"] = fmt.Sprintf(w.trafficOf, v["devices"], strconv.FormatInt(u.DeviceLimit.Int64, 10))
	}
	v["link"] = b.subURL(ctx, u)
	return v
}

func (b *Bot) brand(ctx context.Context) string { return brandOf(ctx, b.d.Backend) }

func brandOf(ctx context.Context, be Backend) string {
	if s := be.Brand(ctx); s != "" {
		return s
	}
	return "VPN"
}

func (b *Bot) supportURL(ctx context.Context) string {
	s := b.d.Backend.SupportURL(ctx)
	if tgate.SafeURL(s) {
		return s
	}
	return ""
}

func (b *Bot) subURL(ctx context.Context, u db.User) string {
	return b.d.Backend.SubURL(ctx, u)
}

func (b *Bot) poolsOf(ctx context.Context, userID int64) []Pool {
	pools, err := b.d.Backend.Pools(ctx, userID, b.d.Now())
	if err != nil {
		return nil
	}
	return pools
}

func formatPoolTraffic(w *words, p Pool) string {
	line := fmt.Sprintf(w.trafficOf, w.bytes(p.Used), w.withPackages(p.Limit, p.Extra))
	if p.Exhausted {
		line += " — " + w.poolOut
	}
	return line
}

func formatPoolLine(w *words, p Pool) string {
	return p.Name + ": " + formatPoolTraffic(w, p)
}

func (b *Bot) poolLines(ctx context.Context, w *words, userID int64) []string {
	pools := b.poolsOf(ctx, userID)
	out := make([]string, 0, len(pools))
	for _, p := range pools {
		out = append(out, formatPoolLine(w, p))
	}
	return out
}
