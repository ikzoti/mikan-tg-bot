package tgbot

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"

	"mikanbot/internal/db"
	"mikanbot/internal/domain"
	"mikanbot/internal/events"
	"mikanbot/internal/tgate"
)

func gone(err error) bool {
	return errors.Is(err, sql.ErrNoRows) || errors.Is(err, domain.ErrNotFound) || errors.Is(err, ErrNotTalking)
}

func (b *Bot) invalidateUser(ctx context.Context, userID int64) {
	if userID <= 0 {
		return
	}
	if inv, ok := b.d.Backend.(interface{ Invalidate(context.Context, int64) }); ok {
		inv.Invalidate(ctx, userID)
	}
}

func (b *Bot) HandleEvent(ctx context.Context, e events.Event) error {
	switch e.Type {
	case events.PaymentPaid, events.PaymentRefunded:
		var p events.Payment
		if err := json.Unmarshal(e.Data, &p); err != nil || e.TgID == 0 {
			return nil
		}
		// Evict any 2-second SDK card cache so payment/refund notices show fresh expiry & device limits.
		b.invalidateUser(ctx, e.UserID)
		var u db.User
		if e.UserID != 0 {
			var err error
			if u, err = b.d.Backend.User(ctx, e.UserID); err != nil {
				if !gone(err) {
					return err
				}
				u = db.User{}
			}
		}
		if u.SDKLink != nil && u.SDKOwner != e.TgID {
			u = db.User{}
		}
		if e.Type == events.PaymentPaid {
			if u.ID == 0 {
				return nil
			}
			b.paid(ctx, e.TgID, p, u)
			b.autoEvent(ctx, e, u)
		} else {
			b.refunded(ctx, e.TgID, p, u)
		}
	case events.TrialNotGiven:
		var n events.NotGiven
		if err := json.Unmarshal(e.Data, &n); err != nil || e.TgID == 0 {
			return nil
		}
		if n.Refund == events.RefundedManually {
			b.trialNotGiven(ctx, e.TgID, n)
		}
	case events.UserExpiring, events.UserExpired, events.Traffic90, events.Traffic100:
		if e.TgID == 0 {
			return nil
		}
		b.invalidateUser(ctx, e.UserID)
		var n events.Notice
		_ = json.Unmarshal(e.Data, &n)
		kind := noticeKind(e.Type, n.Days)
		u, err := b.d.Backend.User(ctx, e.UserID)
		if gone(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if u.SDKLink != nil && u.SDKOwner != e.TgID {
			return nil
		}
		if b.autoEvent(ctx, e, u) {
			return nil
		}
		bi := b.builtinOf(kind)
		if bi.Mode == "off" {
			return nil
		}
		cfg := b.config(ctx)
		w := wordsFor(cfg.Lang)
		now := b.d.Now()
		if bi.Mode == "own" {
			b.ownBuiltin(ctx, kind, e.TgID, u.ID, b.noticeVars(ctx, w, e.TgID, u), true)
			return nil
		}
		text, kb := b.noticeMessage(ctx, cfg, w, u, kind, now)
		silent, chat := cfg.QuietNight && night(now), e.TgID
		b.d.Outbox.Notice(chat, func(ctx context.Context, c *tgate.Client) error {
			_, err := c.Send(ctx, chat, text, kb, silent)
			return err
		}, b.countBuiltin(kind))
	}
	return nil
}

// WebhookMessage delivers the administrator's custom reaction to a signed Mikan webhook.
func (b *Bot) WebhookMessage(ctx context.Context, e events.Event) error {
	if b.x == nil || b.x.e.Auto == nil {
		return nil
	}
	rule, ok := b.x.e.Auto.Get().Hooks[e.Type]
	if !ok || !rule.On {
		return nil
	}
	chat := rule.Chat
	if chat == 0 {
		chat = e.TgID
	}
	if chat == 0 {
		return nil
	}
	pm := b.prepareMsg(ctx, rule.Message, "h."+e.Type)
	vars := map[string]string{
		"brand":      pm.brand,
		"first_name": b.firstName(chat),
		"event":      e.Type,
		"event_id":   strconv.FormatInt(e.ID, 10),
		"user_id":    strconv.FormatInt(e.UserID, 10),
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(e.Data, &fields)
	for key, raw := range fields {
		var val string
		if json.Unmarshal(raw, &val) == nil {
			vars["data_"+key] = val
			continue
		}
		if string(raw) == "true" || string(raw) == "false" {
			vars["data_"+key] = string(raw)
			continue
		}
		var n json.Number
		if json.Unmarshal(raw, &n) == nil {
			vars["data_"+key] = n.String()
		}
	}
	if e.TgID == chat {
		pm.subject = e.UserID
	}
	done := make(chan error, 1)
	b.queueAdmin(chat, pm, vars, e.UserID != 0 && chat == e.TgID, "notice", func(err error) { done <- err })
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-done:
		var ae *tgate.APIError
		if errors.As(err, &ae) && (ae.Code == 400 || ae.Code == 403) {
			b.d.Log.Warn("webhook message refused", "event", e.ID, "telegram_code", ae.Code)
			return nil
		}
		return err
	}
}
