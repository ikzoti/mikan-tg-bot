package tgbot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"html"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"mikanbot/internal/db"
	"mikanbot/internal/events"
	"mikanbot/internal/plus"
	"mikanbot/internal/tgate"
)

const (
	autoEvery     = 30 * time.Second
	staleDue      = 24 * time.Hour
	maxDueTries   = 8
	subErrBackoff = 10 * time.Minute
	staleTermAge  = 90 * 24 * time.Hour
)

type autoState struct {
	mu           sync.Mutex
	told         map[string]time.Time
	forgot       time.Time
	endFailUntil map[int64]time.Time // prevents N+1 API storms on failing subscriptions
}

func (s *autoState) warn(log interface{ Warn(string, ...any) }, msg string, args ...any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.told == nil {
		s.told = map[string]time.Time{}
	}
	if time.Since(s.told[msg]) < time.Hour {
		return
	}
	s.told[msg] = time.Now()
	log.Warn(msg, args...)
}

func (s *autoState) subBackoffActive(subID int64, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return now.Before(s.endFailUntil[subID])
}

func (s *autoState) markSubFailed(subID int64, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.endFailUntil == nil {
		s.endFailUntil = map[int64]time.Time{}
	}
	s.endFailUntil[subID] = now.Add(subErrBackoff)
	if len(s.endFailUntil) > 2000 {
		for k, until := range s.endFailUntil {
			if now.After(until) {
				delete(s.endFailUntil, k)
			}
		}
	}
}

func (b *Bot) AutoRun(ctx context.Context) {
	if b.x == nil || b.x.e.Auto == nil || b.x.e.Chats == nil {
		return
	}
	t := time.NewTicker(autoEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			b.autoTick(ctx)
		}
	}
}

func (b *Bot) autoTick(ctx context.Context) {
	e := b.x.e
	if !e.Auto.Loaded() || !e.Chats.Loaded() || !b.Holds(ctx) {
		return
	}
	a := e.Auto.Get()
	now := b.d.Now()
	for _, it := range e.Chats.TakeDue(now) {
		r, ok := a.Rule(it.Rule)
		origAt := it.OrigAt
		if origAt == 0 {
			origAt = it.At
		}
		if !ok || !r.On || now.Unix()-origAt > int64(staleDue/time.Second) {
			continue
		}
		b.sendDue(ctx, r, it)
	}
	var own, ends []plus.Rule
	for _, r := range a.Rules {
		switch {
		case r.On && (r.Trigger == "start" || r.Trigger == "no_sub"):
			own = append(own, r)
		case r.On && (r.Trigger == "before_end" || r.Trigger == "after_end"):
			ends = append(ends, r)
		}
	}
	if len(own) > 0 {
		b.ownTriggers(ctx, own, now)
	}
	if len(ends) > 0 {
		b.endTriggers(ctx, ends, now)
	}
	b.x.auto.mu.Lock()
	forget := now.Sub(b.x.auto.forgot) > 24*time.Hour
	if forget {
		b.x.auto.forgot = now
	}
	b.x.auto.mu.Unlock()
	if forget {
		e.Chats.Forget(func(mark string) bool {
			id, _, _ := strings.Cut(mark, ":")
			_, ok := a.Rule(id)
			return ok
		}, staleTermAge)
		if e.Stats != nil {
			e.Stats.Forget(func(key string) bool {
				kind, id, _ := strings.Cut(key, ".")
				if kind != "r" {
					return true
				}
				_, ok := a.Rule(id)
				return ok
			})
			e.Stats.PruneOlder("b.", staleTermAge)
		}
	}
}

func (b *Bot) ownTriggers(ctx context.Context, rules []plus.Rule, now time.Time) {
	e := b.x.e
	var byTg map[int64][]plus.Sub
	usersOK := false
	if e.Users != nil {
		var at time.Time
		var err error
		byTg, at, err = e.Users.Snapshot()
		usersOK = !at.IsZero() && err == nil
	}
	t := now.Unix()
	type send struct {
		tg int64
		r  plus.Rule
	}
	var out []send
	e.Chats.EachLight(func(tg int64, ch *plus.Chat) {
		if !ch.Start || ch.First == 0 || ch.Blocked != 0 {
			return
		}
		for _, r := range rules {
			due := ch.First + r.Delay*60
			if ch.First < r.Created || due > t || t-due > int64(staleDue/time.Second) || ch.Sent[r.ID] != 0 {
				continue
			}
			if r.Trigger == "no_sub" {
				if !usersOK {
					b.x.auto.warn(b.d.Log, "auto: «не оформил подписку» needs panel subscriber list")
					continue
				}
				if len(byTg[tg]) > 0 {
					continue
				}
			}
			out = append(out, send{tg, r})
		}
	})
	noSub := 0
	for _, s := range out {
		if s.r.Trigger == "no_sub" {
			noSub++
		}
	}
	fresh := noSub > 20 && e.Users.Refresh(ctx) == nil
	if fresh {
		byTg, _, _ = e.Users.Snapshot()
	}
	if len(out) == 0 {
		return
	}
	w := wordsFor(b.config(ctx).Lang)
	prepared := map[string]adminMsg{}
	for _, s := range out {
		hasSub := len(byTg[s.tg]) > 0
		if s.r.Trigger == "no_sub" {
			var subs []plus.Sub
			var err error
			if fresh {
				subs = byTg[s.tg]
			} else {
				subs, err = e.Users.OfTg(ctx, s.tg)
			}
			if err != nil || len(subs) > 0 {
				if err == nil {
					e.Chats.MarkSent(s.tg, s.r.ID, t)
				}
				continue
			}
			hasSub = false
		}
		e.Chats.MarkSent(s.tg, s.r.ID, t)
		pm, ok := prepared[s.r.ID]
		if !ok {
			pm = b.prepareMsg(ctx, s.r.Message, "r."+s.r.ID)
			prepared[s.r.ID] = pm
		}
		b.queueAdmin(s.tg, pm, b.autoVars(ctx, w, pm.brand, s.tg, nil, nil), hasSub, "notice", nil)
	}
}

func (b *Bot) autoEvent(ctx context.Context, e events.Event, u db.User) (replace bool) {
	if b.x == nil || b.x.e.Auto == nil || b.x.e.Chats == nil || e.TgID == 0 {
		return false
	}
	trig, days, kind := "", 0, ""
	switch e.Type {
	case events.PaymentPaid:
		var p events.Payment
		if json.Unmarshal(e.Data, &p) != nil {
			return false
		}
		if p.Kind != "new" && p.Kind != "renew" {
			return false
		}
		trig, kind = "paid", p.Kind
	case events.UserExpiring:
		var n events.Notice
		_ = json.Unmarshal(e.Data, &n)
		trig, days = "expiring", n.Days
	case events.UserExpired:
		trig = "expired"
	case events.Traffic90:
		trig = "traffic_90"
	case events.Traffic100:
		trig = "traffic_100"
	default:
		return false
	}
	chats := b.x.e.Chats
	now := b.d.Now()
	for _, r := range b.x.e.Auto.Get().Rules {
		switch {
		case !r.On || r.Trigger != trig:
			continue
		case trig == "expiring" && r.Days != 0 && r.Days != days:
			continue
		case trig == "paid" && r.First && kind != "new":
			continue
		case len(r.Tariffs) > 0 && !slices.Contains(r.Tariffs, eventTariff(ctx, b, e, u)):
			continue
		case !e.At.IsZero() && e.At.Unix() < r.Created:
			continue
		}
		replace = replace || r.Replace
		if e.ID != 0 && chats.Sent(e.TgID, r.ID) >= e.ID {
			continue
		}
		chats.MarkSent(e.TgID, r.ID, e.ID)
		if r.Delay > 0 {
			dueAt := now.Add(time.Duration(r.Delay) * time.Minute).Unix()
			chats.AddDue(e.TgID, plus.Due{Rule: r.ID, At: dueAt, OrigAt: dueAt, User: e.UserID, Event: e.ID})
			continue
		}
		pm := b.prepareMsg(ctx, r.Message, "r."+r.ID)
		pm.subject = u.ID
		b.queueAdmin(e.TgID, pm, b.autoVars(ctx, wordsFor(b.config(ctx).Lang), pm.brand, e.TgID, &u, nil), u.ID != 0, "notice", nil)
	}
	return replace
}

func (b *Bot) sendDue(ctx context.Context, r plus.Rule, it plus.DueItem) {
	var sub *plus.Sub
	if it.User != 0 && b.x.e.Users != nil {
		s, err := b.x.e.Users.One(ctx, it.User)
		switch {
		case err == nil:
			sub = &s
		case errors.Is(err, plus.ErrNotFound):
			return
		case errors.Is(err, plus.ErrNoUsersAll):
			if r.Trigger == "expired" || r.Trigger == "expiring" {
				b.x.auto.warn(b.d.Log, "auto: delayed term message needs panel subscriber list")
				return
			}
		default:
			tries := it.Tries + 1
			if tries >= maxDueTries {
				return
			}
			origAt := it.OrigAt
			if origAt == 0 {
				origAt = it.At
			}
			backoff := min(time.Minute<<min(tries-1, 5), 30*time.Minute)
			b.x.e.Chats.AddDue(it.TgID, plus.Due{
				Rule:   it.Rule,
				At:     b.d.Now().Add(backoff).Unix(),
				OrigAt: origAt,
				Tries:  tries,
				User:   it.User,
				Event:  it.Event,
			})
			return
		}
	}
	if sub != nil && len(r.Tariffs) > 0 && !slices.Contains(r.Tariffs, sub.TariffName) {
		return
	}
	if sub != nil {
		now := b.d.Now()
		switch r.Trigger {
		case "expired":
			if sub.Works() {
				return
			}
		case "expiring":
			if !sub.Works() || sub.ExpiresAt == nil || !sub.ExpiresAt.After(now) || sub.ExpiresAt.After(now.Add(4*24*time.Hour)) {
				return
			}
		}
	}
	pm := b.prepareMsg(ctx, r.Message, "r."+r.ID)
	pm.subject = it.User
	b.queueAdmin(it.TgID, pm, b.autoVars(ctx, wordsFor(b.config(ctx).Lang), pm.brand, it.TgID, nil, sub), sub != nil, "notice", nil)
}

func (b *Bot) autoVars(ctx context.Context, w *words, brand string, tg int64, u *db.User, sub *plus.Sub) map[string]string {
	v := b.msgVars(w, brand, tg, sub)
	if u != nil && u.ID != 0 {
		for k, x := range b.vars(ctx, w, *u, b.d.Now()) {
			v[k] = x
		}
		v["first_name"] = b.firstName(tg)
	}
	return v
}

type adminMsg struct {
	m        plus.Message
	tag      string
	brand    string
	cfg      Config
	subject  int64
	personal bool
	quiet    bool
	kb       [2]*tgate.Keyboard
}

func (b *Bot) prepareMsg(ctx context.Context, m plus.Message, tag string) adminMsg {
	cfg := b.config(ctx)
	w := wordsFor(cfg.Lang)
	pm := adminMsg{m: m, tag: tag, cfg: cfg, brand: b.brand(ctx), quiet: cfg.QuietNight}
	for _, row := range m.Rows {
		for _, a := range row {
			if a.Status != "" || a.Subs != "" || a.LabelMany != "" || len(a.Tariffs) > 0 ||
				strings.Contains(a.URL, "{") || strings.Contains(a.Label, "{subs_count}") ||
				strings.Contains(a.LabelMany, "{subs_count}") ||
				a.Do == "qr" || a.Do == "copy" || a.Do == "subs" {
				pm.personal = true
			}
		}
	}
	if pm.personal {
		return pm
	}
	for i, s := range []subsOf{{}, {ok: true, n: 1}} {
		if rows := b.actionRows(ctx, cfg, w, 0, m.Rows, "", true, tag, s); len(rows) > 0 {
			pm.kb[i] = &tgate.Keyboard{InlineKeyboard: rows}
		}
	}
	return pm
}

func (b *Bot) queueAdmin(chat int64, pm adminMsg, vars map[string]string, withSub bool, lane string, done func(error)) {
	vars["tg_id"] = strconv.FormatInt(chat, 10)
	send := func(ctx context.Context, c *tgate.Client) error {
		ctx = tgate.WithPriority(ctx, lane)
		kb := pm.kb[0]
		if withSub {
			kb = pm.kb[1]
		}
		if pm.personal || strings.Contains(pm.m.Text, "{link}") && vars["link"] == "" {
			s, err := b.messageSubscription(ctx, chat, pm.subject)
			if err != nil {
				return err
			}
			if s.ok {
				u := s.u
				s.link = b.subURL(ctx, u)
				if needsTariff(pm.m.Rows) {
					s.tariff = b.tariffName(ctx, u.TariffID.Int64, u.TariffID.Valid)
				}
			}
			if vars["link"] == "" {
				vars["link"] = s.link
			}
			if pm.personal {
				kb = nil
				if rows := b.actionRows(ctx, pm.cfg, wordsFor(pm.cfg.Lang), chat, pm.m.Rows, "", true, pm.tag, s); len(rows) > 0 {
					kb = &tgate.Keyboard{InlineKeyboard: rows}
				}
			}
		}
		text := render(pm.m.Text, vars)
		silent := pm.quiet && night(b.d.Now())
		if media := pm.m.Attachment(); media != nil {
			plain := html.UnescapeString(htmlTagRe.ReplaceAllString(text, ""))
			if utf16Len(plain) <= telegramMaxCaptionUTF16 {
				_, err := c.SendMedia(ctx, chat, media.Kind, media.Source, text, kb, silent)
				if err == nil || !tgate.IsMediaError(err) {
					return err
				}
				if b.x != nil {
					b.x.onMediaRefused(media.Kind, err)
				}
			}
		}
		fallbackText := text
		if strings.TrimSpace(fallbackText) == "" {
			fallbackText = "—"
		}
		_, err := c.Send(ctx, chat, fallbackText, kb, silent)
		return err
	}
	counted := func(err error) {
		if err == nil && b.x != nil && b.x.e.Stats != nil {
			b.x.e.Stats.Sent(pm.tag)
		}
		if done != nil {
			done(err)
		}
	}
	if lane == "bulk" {
		b.d.Outbox.Bulk(chat, send, counted)
		return
	}
	b.d.Outbox.Notice(chat, send, counted)
}

func (b *Bot) messageSubscription(ctx context.Context, chat, id int64) (subsOf, error) {
	if id > 0 {
		u, err := b.d.Backend.User(ctx, id)
		if gone(err) {
			return subsOf{}, nil
		}
		if err != nil {
			return subsOf{}, err
		}
		if u.SDKLink != nil {
			if u.SDKOwner != chat {
				return subsOf{}, nil
			}
			n := 1
			if b.x != nil && b.x.e.Users != nil {
				if byTg, _, sErr := b.x.e.Users.Snapshot(); sErr == nil {
					if cnt := len(byTg[chat]); cnt > n {
						n = cnt
					}
				}
			}
			return subsOf{u: u, ok: true, n: n}, nil
		}
	}
	list, u, ok := b.subs(ctx, chat)
	return subsOf{list: list, u: u, ok: ok}, nil
}

func (b *Bot) msgVars(w *words, brand string, tg int64, sub *plus.Sub) map[string]string {
	v := map[string]string{"brand": brand, "first_name": b.firstName(tg)}
	if sub != nil {
		v["name"] = sub.Name
		v["tariff"] = sub.TariffName
		if sub.ExpiresAt != nil {
			exp := sub.ExpiresAt.UTC()
			left := int((exp.Sub(b.d.Now()) + 24*time.Hour - time.Second) / (24 * time.Hour))
			v["until"] = w.date(exp)
			v["days"] = w.days(max(0, left))
		}
	}
	return v
}

func (b *Bot) TestMessage(ctx context.Context, chat int64, m plus.Message) error {
	if b.x == nil {
		return ErrNotHolder
	}
	if !b.Holds(ctx) {
		return ErrNotHolder
	}
	done := make(chan error, 1)
	var sub *plus.Sub
	if b.x.e.Users != nil {
		if subs, err := b.x.e.Users.OfTg(ctx, chat); err == nil {
			sub = pickSub(subs)
		}
	}
	pm := b.prepareMsg(ctx, m, "")
	vars := b.msgVars(wordsFor(b.config(ctx).Lang), pm.brand, chat, sub)
	if sub != nil {
		pm.subject = sub.ID
	}
	b.queueAdmin(chat, pm, vars, sub != nil, "", func(err error) { done <- err })
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (b *Bot) SendBackup(ctx context.Context, chat int64, filename string, data []byte, caption string) error {
	if b.x == nil || !b.Holds(ctx) {
		return ErrNotHolder
	}
	_, err := b.d.Client.SendDocument(tgate.WithPriority(ctx, "notice"), chat, filename, bytes.NewReader(data), int64(len(data)), caption)
	return err
}

var Vars = []struct {
	Key  string `json:"key"`
	Hint string `json:"hint"`
}{
	{"first_name", "имя в Telegram"},
	{"brand", "название сервиса"},
	{"name", "название подписки"},
	{"tariff", "название тарифа"},
	{"until", "дата окончания"},
	{"days", "сколько дней осталось"},
	{"link", "ссылка подписки"},
	{"tg_id", "Telegram ID получателя"},
}

func eventTariff(ctx context.Context, b *Bot, e events.Event, u db.User) string {
	if e.Type == events.PaymentPaid {
		var p events.Payment
		if json.Unmarshal(e.Data, &p) == nil && p.TariffName != "" {
			return p.TariffName
		}
	}
	return b.tariffName(ctx, u.TariffID.Int64, u.TariffID.Valid)
}

func (b *Bot) endTriggers(ctx context.Context, rules []plus.Rule, now time.Time) {
	e := b.x.e
	if e.Users == nil {
		return
	}
	byTg, at, err := e.Users.Snapshot()
	if err != nil || at.IsZero() {
		b.x.auto.warn(b.d.Log, "auto: end triggers need panel subscriber list")
		return
	}
	t := now.Unix()
	w := wordsFor(b.config(ctx).Lang)
	prepared := map[string]adminMsg{}
	for tg, subs := range byTg {
		if ch, ok := e.Chats.Get(tg); ok && ch.Blocked != 0 {
			continue
		}
		for _, s := range subs {
			if s.ExpiresAt == nil || b.x.auto.subBackoffActive(s.ID, now) {
				continue
			}
			exp := s.ExpiresAt.Unix()
			var (
				fetched bool
				fresh   plus.Sub
			)
			for _, r := range rules {
				if !endDue(r, s, exp, t) {
					continue
				}
				key := r.ID + ":" + strconv.FormatInt(s.ID, 10)
				if e.Chats.Sent(tg, key) == exp {
					continue
				}
				if !fetched {
					var err error
					fresh, err = e.Users.One(ctx, s.ID)
					if err != nil {
						b.x.auto.markSubFailed(s.ID, now)
						break
					}
					fetched = true
				}
				if fresh.ExpiresAt == nil || fresh.ExpiresAt.Unix() != exp {
					// Subscription was renewed or modified since the last snapshot: back off until next refresh.
					b.x.auto.markSubFailed(s.ID, now)
					break
				}
				if !endDue(r, fresh, exp, t) {
					continue
				}
				e.Chats.MarkSent(tg, key, exp)
				pm, ok := prepared[r.ID]
				if !ok {
					pm = b.prepareMsg(ctx, r.Message, "r."+r.ID)
					prepared[r.ID] = pm
				}
				pm.subject = fresh.ID
				b.queueAdmin(tg, pm, b.msgVars(w, pm.brand, tg, &fresh), true, "notice", nil)
			}
		}
	}
}

func endDue(r plus.Rule, s plus.Sub, exp, t int64) bool {
	if len(r.Tariffs) > 0 && !slices.Contains(r.Tariffs, s.TariffName) {
		return false
	}
	var due int64
	switch r.Trigger {
	case "before_end":
		due = exp - r.Delay*60
		if t >= exp || !s.Works() {
			return false
		}
	case "after_end":
		due = exp + r.Delay*60
		if s.Works() || s.State == "disabled" {
			return false
		}
	default:
		return false
	}
	return t >= due && due >= r.Created && t-due <= int64(staleDue/time.Second)
}
