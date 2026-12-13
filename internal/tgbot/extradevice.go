package tgbot

import (
	"context"
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"

	"mikanbot/internal/billing"
	"mikanbot/internal/db"
	"mikanbot/internal/tgate"
)

// One more device for the shown subscription (official Mikan v0.5.3.1 Shop.DeviceOfferFor /
// Shop.DeviceInvoice). Callback data: e (or e:d when opened from Devices), ep:<provider>.

// deviceOffer returns the extra-device offer for subscription userID; ok is false when not offered.
func (b *Bot) deviceOffer(ctx context.Context, userID int64) (billing.DeviceOffer, billing.Available, bool) {
	o, av, ok, err := b.d.Backend.Shop().DeviceOfferFor(ctx, userID)
	if err != nil && !ok {
		return o, av, false
	}
	return o, av, ok
}

// extraDevice draws the screens of buying one more device for subscription u.
func (b *Bot) extraDevice(ctx context.Context, w *words, chat int64, u db.User, cmd, arg, notice string) (string, *tgate.Keyboard) {
	backCode := "s"
	if arg == "d" {
		backCode = "d"
	}
	back := []tgate.Button{{Text: w.back, CallbackData: backCode}}
	if cmd == "ep" {
		return b.deviceInvoice(ctx, w, chat, u.ID, arg, []tgate.Button{{Text: w.back, CallbackData: "e"}})
	}
	o, av, ok := b.deviceOffer(ctx, u.ID)
	if !ok {
		return html.EscapeString(w.deviceGone), &tgate.Keyboard{InlineKeyboard: [][]tgate.Button{back}}
	}
	termNote := ""
	switch {
	case o.Keep:
		termNote = w.deviceKeep
	case o.Expiry.Valid:
		termNote = fmt.Sprintf(w.deviceUntil, w.date(time.Unix(o.Expiry.Int64, 0).UTC()))
	}
	left := o.Max - o.Extra
	leftNote := ""
	if left > 0 {
		leftNote = fmt.Sprintf(w.deviceLeft, left)
	}
	kb := &tgate.Keyboard{InlineKeyboard: append(w.payButtons("ep:", o.Stars, o.Rub, av, b.addonName(ctx)), back)}

	if text, ok := b.deviceScreenText(ctx, w, u, o, termNote, leftNote, left, notice); ok {
		return text, kb
	}
	lines := []string{"<b>" + html.EscapeString(fmt.Sprintf(w.deviceTitle, u.Name)) + "</b>", "",
		html.EscapeString(fmt.Sprintf(w.deviceNow, o.Limit, o.Limit+1))}
	if termNote != "" {
		lines = append(lines, html.EscapeString(termNote))
	}
	if leftNote != "" {
		lines = append(lines, html.EscapeString(leftNote))
	}
	if notice != "" {
		lines = append([]string{html.EscapeString(notice), ""}, lines...)
	}
	lines = append(lines, "", w.payHow)
	return strings.Join(lines, "\n"), kb
}

// deviceInvoice opens the invoice for one more device; like shopInvoice it runs off the update loop.
func (b *Bot) deviceInvoice(ctx context.Context, w *words, chat, userID int64, code string, back []tgate.Button) (string, *tgate.Keyboard) {
	provider, ok := providerOf(code)
	if !ok {
		return html.EscapeString(w.payUnavailable), &tgate.Keyboard{InlineKeyboard: [][]tgate.Button{back}}
	}
	p, err := b.d.Backend.Shop().DeviceInvoice(ctx, billing.DeviceRequest{TgID: chat, UserID: userID, Provider: provider})
	if err != nil {
		msg := w.payError(err)
		if msg == w.notForSale {
			msg = w.deviceGone
		}
		return html.EscapeString(msg), &tgate.Keyboard{InlineKeyboard: [][]tgate.Button{back}}
	}
	if p.PayUrl == "" && p.Provider == billing.Balance {
		return fmt.Sprintf("✅ Оплата с баланса получена (%s) — %s.", html.EscapeString(w.price(p.Amount, p.Currency)), w.payDevice),
			&tgate.Keyboard{InlineKeyboard: [][]tgate.Button{{{Text: w.back, CallbackData: "s"}}}}
	}
	text := fmt.Sprintf(w.invoice, html.EscapeString(p.TariffName), html.EscapeString(w.price(p.Amount, p.Currency)), w.payDevice)
	return text, &tgate.Keyboard{InlineKeyboard: [][]tgate.Button{{{Text: fmt.Sprintf(w.payButton, w.price(p.Amount, p.Currency)), URL: p.PayUrl}}, back}}
}

func (b *Bot) deviceScreenText(ctx context.Context, w *words, u db.User, o billing.DeviceOffer, termNote, leftNote string, left int64, notice string) (string, bool) {
	tpl := b.tpl(tplDevice)
	if tpl == "" {
		return "", false
	}
	price := w.cheapest(billing.Offer{Stars: o.Stars, Rub: o.Rub})
	text := fillTemplate(tpl, map[string]string{
		"title":    fmt.Sprintf(w.deviceTitle, u.Name),
		"name":     u.Name,
		"brand":    b.brand(ctx),
		"now":      fmt.Sprintf(w.deviceNow, o.Limit, o.Limit+1),
		"limit":    strconv.FormatInt(o.Limit, 10),
		"next":     strconv.FormatInt(o.Limit+1, 10),
		"term":     termNote,
		"left":     leftNote,
		"left_num": strconv.FormatInt(max(0, left), 10),
		"price":    price,
		"question": w.payHow,
	}, nil)
	return withNoticeHTML(notice, text), true
}
