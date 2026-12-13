package tgbot

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"mikanbot/internal/db"
	"mikanbot/internal/guard"
	"mikanbot/internal/plus"
	"mikanbot/internal/tgate"
)

// Deps is what the bot's screens need: the panel's data and the way to Telegram.
type Deps struct {
	Backend Backend
	Client  *tgate.Client
	Outbox  *tgate.Outbox
	Go      func(f func())
	Log     *slog.Logger
	Now     func() time.Time
	Guard   *guard.Guard
	KV      *plus.KV
}

// Bot handles subscriber screens, shop flows, notifications, and automations.
type Bot struct {
	d Deps

	mu            sync.Mutex
	transfers     map[int64]transfer
	refused       map[string]time.Time
	lastRefusedGC time.Time

	x *ext
}

func New(d Deps) *Bot {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Guard == nil {
		d.Guard = guard.New(guard.DefaultConfig(), d.Now)
	}
	return &Bot{d: d, transfers: map[int64]transfer{}, refused: map[string]time.Time{}}
}

// Guard returns the active anti-abuse guard for diagnostics and live config updates.
func (b *Bot) Guard() *guard.Guard { return b.d.Guard }

func (b *Bot) config(ctx context.Context) Config {
	return b.d.Backend.Config(ctx)
}

func (b *Bot) Started(ctx context.Context) error {
	cfg := b.config(ctx)
	w := wordsFor(cfg.Lang)
	text, u := "", b.miniAppURL(ctx, cfg)
	if u != "" {
		text = w.menuApp
	}
	return errors.Join(b.d.Client.SetCommands(ctx, w.commands), b.d.Client.SetMenuButton(ctx, text, u))
}

// isPrivateChat strictly isolates the bot to private 1:1 Telegram chats (defense-in-depth
// against accidental leaks of subscription URLs in groups/channels).
func isPrivateChat(ch tgate.Chat) bool {
	if ch.ID <= 0 {
		return false
	}
	return ch.Type == "" || ch.Type == "private"
}

// Update processes a single Telegram update after enforcing private-chat isolation and rate limits.
func (b *Bot) Update(ctx context.Context, up tgate.Update) {
	switch {
	case up.CallbackQuery != nil && up.CallbackQuery.Message != nil:
		q := up.CallbackQuery
		if q.From.IsBot {
			return
		}
		if !isPrivateChat(q.Message.Chat) {
			b.d.Guard.RecordNonPrivate()
			return
		}
		if !b.d.Guard.AllowInteraction(q.Message.Chat.ID) {
			return
		}
		b.seen(up)
		if cmd, rest, _ := strings.Cut(q.Data, ":"); cmd == "ta" || cmd == "tx" {
			b.onTransfer(ctx, q)
		} else if cmd == freshCode {
			b.onFresh(ctx, q, rest)
		} else if cmd == taggedCode {
			b.onTagged(ctx, q, rest)
		} else {
			b.onPress(ctx, q)
		}
	case up.Message != nil && up.Message.From != nil:
		m := up.Message
		if m.From.IsBot {
			return
		}
		if !isPrivateChat(m.Chat) {
			b.d.Guard.RecordNonPrivate()
			return
		}
		if !b.d.Guard.AllowInteraction(m.Chat.ID) {
			return
		}
		b.seen(up)
		b.onMessage(ctx, m)
	}
}

var (
	linkInText  = regexp.MustCompile(`https?://\S+`)
	nativeToken = regexp.MustCompile(`^[A-Za-z0-9]{24}$`)
)

const maxLinksRead = 3

func (b *Bot) onMessage(ctx context.Context, m *tgate.Message) {
	chat := m.Chat.ID
	cfg := b.config(ctx)
	w := wordsFor(cfg.Lang)
	if cfg.CleanChat {
		b.tidy(chat, m.MessageID)
	}
	var notice string
	text := strings.TrimSpace(m.Text)
	switch {
	case strings.HasPrefix(text, "/start "):
		if !b.d.Guard.AllowLinkAttempt(chat) {
			notice = "Слишком много попыток подключения подряд. Попробуйте позже."
		} else {
			notice = b.linkByCode(ctx, w, chat, who(m.From), strings.TrimSpace(strings.TrimPrefix(text, "/start ")))
		}
	default:
		if linkInText.MatchString(text) {
			if !b.d.Guard.AllowLinkAttempt(chat) {
				notice = "Слишком много попыток подключения подряд. Попробуйте позже."
			} else {
				notice = b.linkByAddress(ctx, w, chat, who(m.From), text)
			}
		}
	}
	b.freshMenu(chat, notice)
}

func (b *Bot) freshMenu(chat int64, notice string) {
	b.d.Outbox.Reply(chat, "menu:"+strconv.FormatInt(chat, 10), 1, func(ctx context.Context, c *tgate.Client) error {
		return b.sendMenu(ctx, c, chat, notice)
	})
}

func (b *Bot) sendMenu(ctx context.Context, c *tgate.Client, chat int64, notice string) error {
	page := b.screen(ctx, b.config(ctx), chat, "m", notice)
	return b.replaceMenu(ctx, c, chat, page)
}

func (b *Bot) replaceMenu(ctx context.Context, c *tgate.Client, chat int64, page menuPage) error {
	sent, err := page.send(ctx, c, chat)
	if err != nil && page.media != nil && tgate.IsMediaError(err) {
		if b.x != nil {
			b.x.onMediaRefused(page.media.Kind, err)
		} else if b.d.Log != nil {
			b.d.Log.Warn("telegram rejected screen media, sent text fallback", "kind", page.media.Kind, "err", err)
		}
		fallbackText := page.text
		if strings.TrimSpace(fallbackText) == "" {
			fallbackText = "—"
		}
		sent, err = c.Send(ctx, chat, fallbackText, page.kb, false)
	}
	if err != nil {
		return err
	}
	if old, err := b.d.Backend.Chat(ctx, chat); err == nil && old.MenuMsgID != 0 && old.MenuMsgID != sent.MessageID {
		b.tidy(chat, old.MenuMsgID)
	}
	_ = b.d.Backend.SetMenu(ctx, chat, sent.MessageID)
	return nil
}

func (b *Bot) tidy(chat, msg int64) {
	b.d.Outbox.Tidy(chat, func(ctx context.Context, c *tgate.Client) error {
		err := c.Delete(ctx, chat, msg)
		var ae *tgate.APIError
		if errors.As(err, &ae) && ae.Code != 429 {
			return nil
		}
		return err
	})
}

func (b *Bot) answer(ctx context.Context, id string) {
	if !b.firstAnswer(id) {
		return
	}
	b.d.Go(func() { b.answerNow(ctx, id) })
}

func (b *Bot) onPress(ctx context.Context, q *tgate.CallbackQuery) {
	chat, msg := q.Message.Chat.ID, q.Message.MessageID
	b.answer(ctx, q.ID)
	data, notice := b.act(ctx, chat, q.Data)
	b.d.Outbox.Press(chat, "edit:"+strconv.FormatInt(chat, 10)+":"+strconv.FormatInt(msg, 10), func(ctx context.Context, c *tgate.Client) error {
		page := b.screen(ctx, b.config(ctx), chat, data, notice)
		if page.media != nil || page.qr != "" || q.Message.Text == "" {
			return b.replaceMenu(ctx, c, chat, page)
		}
		if err := c.Edit(ctx, chat, msg, page.text, page.kb); err != nil {
			var ae *tgate.APIError
			if errors.As(err, &ae) && ae.Code == 429 {
				return err
			}
			return b.replaceMenu(ctx, c, chat, page)
		}
		_ = b.d.Backend.SetMenu(ctx, chat, msg)
		return nil
	})
}

func (b *Bot) linkByCode(ctx context.Context, w *words, chat int64, name, code string) string {
	id, err := b.d.Backend.UserOfCode(ctx, code)
	switch {
	case errors.Is(err, tgate.ErrLinkExpired):
		return w.linkExpired
	case err != nil:
		return w.linkInvalid
	}
	return b.link(ctx, w, chat, name, id)
}

func (b *Bot) linkByAddress(ctx context.Context, w *words, chat int64, name, text string) string {
	var seen bool
	for _, raw := range linkInText.FindAllString(text, maxLinksRead) {
		u, err := url.Parse(strings.TrimRight(raw, ".,;:!?)]}>\"'»"))
		if err != nil || u.Host == "" {
			continue
		}
		if u.Path != "" && u.Path != "/" {
			seen = true
		}
		if id, ok := b.d.Backend.UserOfAddress(ctx, u.Path); ok {
			return b.link(ctx, w, chat, name, id)
		}
	}
	if seen {
		return w.linkInvalid
	}
	return ""
}

func (b *Bot) link(ctx context.Context, w *words, chat int64, name string, userID int64) string {
	res, err := b.d.Backend.Link(ctx, chat, userID)
	switch {
	case err != nil:
		return w.linkInvalid
	case res.Status == LinkAlready:
		return fmt.Sprintf(w.alreadyLinked, res.User.Name)
	case res.Status == LinkLimit:
		return fmt.Sprintf(w.linkLimit, tgate.MaxLinks)
	case res.Status == LinkTaken:
		return b.askOwner(ctx, w, chat, name, res.User, res.Owner)
	}
	return fmt.Sprintf(w.linked, res.User.Name)
}

func who(u *tgate.User) string {
	switch {
	case u == nil:
		return "?"
	case u.Username != "":
		return "@" + u.Username
	case u.FirstName != "":
		return u.FirstName
	}
	return strconv.FormatInt(u.ID, 10)
}

type transfer struct {
	to    int64
	until time.Time
}

const (
	transferTTL    = time.Hour
	transferRefuse = 24 * time.Hour
	maxTransfers   = 2000
	maxRefused     = 5000
	refuseKVPrefix = "guard.refuse."
)

func refusedKey(userID, chat int64) string {
	return strconv.FormatInt(userID, 10) + ":" + strconv.FormatInt(chat, 10)
}

func (b *Bot) isTransferBlocked(ctx context.Context, userID, chat int64, now time.Time) bool {
	rk := refusedKey(userID, chat)
	b.mu.Lock()
	until := b.refused[rk]
	b.mu.Unlock()
	if now.Before(until) {
		return true
	}
	// Check persistent refusal/cooldown in KV so container restarts don't wipe anti-spam state.
	if b.d.KV != nil {
		if raw, _, err := b.d.KV.Get(ctx, refuseKVPrefix+rk); err == nil {
			if ts, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64); err == nil && ts > now.Unix() {
				b.mu.Lock()
				b.refused[rk] = time.Unix(ts, 0)
				b.mu.Unlock()
				return true
			}
		}
	}
	return false
}

func (b *Bot) setTransferBlock(ctx context.Context, userID, chat int64, ttl time.Duration, now time.Time) {
	rk := refusedKey(userID, chat)
	until := now.Add(ttl)
	b.mu.Lock()
	if len(b.refused) > 2000 && now.Sub(b.lastRefusedGC) >= time.Minute {
		b.lastRefusedGC = now
		for k, u := range b.refused {
			if now.After(u) {
				delete(b.refused, k)
			}
		}
	}
	if _, exists := b.refused[rk]; !exists && len(b.refused) >= maxRefused {
		// Evict a single entry when capped to prevent unbounded RAM growth.
		for k := range b.refused {
			delete(b.refused, k)
			break
		}
	}
	b.refused[rk] = until
	b.mu.Unlock()
	if b.d.KV != nil && ttl > 0 {
		_, _ = b.d.KV.Put(ctx, refuseKVPrefix+rk, []byte(strconv.FormatInt(until.Unix(), 10)), 0, ttl)
	}
}

func (b *Bot) askOwner(ctx context.Context, w *words, chat int64, name string, u db.User, owner int64) string {
	now := b.d.Now()
	if b.isTransferBlocked(ctx, u.ID, chat, now) {
		return w.transferDeniedNew
	}
	b.mu.Lock()
	// Sweep expired transfer entries to bound memory.
	if len(b.transfers) >= maxTransfers {
		for id, tr := range b.transfers {
			if now.After(tr.until) {
				delete(b.transfers, id)
			}
		}
	}
	t, open := b.transfers[u.ID]
	if open && now.After(t.until) {
		delete(b.transfers, u.ID)
		open = false
	}
	switch {
	case open && t.to == chat:
		b.mu.Unlock()
		return w.transferAsked
	case open:
		b.mu.Unlock()
		return w.transferBusy
	case len(b.transfers) >= maxTransfers:
		b.mu.Unlock()
		return w.transferBusy
	}
	b.transfers[u.ID] = transfer{to: chat, until: now.Add(transferTTL)}
	b.mu.Unlock()

	// Set an ignored-request cooldown so an abuser cannot nag the owner repeatedly.
	cdHours := b.d.Guard.Config().TransferCooldownHours
	if cdHours > 0 {
		b.setTransferBlock(ctx, u.ID, chat, time.Duration(cdHours)*time.Hour, now)
	}

	text := html.EscapeString(fmt.Sprintf(w.transferAsk, u.Name, name))
	data := strconv.FormatInt(u.ID, 10) + ":" + strconv.FormatInt(chat, 10)
	kb := &tgate.Keyboard{InlineKeyboard: [][]tgate.Button{{{Text: w.transferAllow, CallbackData: "ta:" + data}, {Text: w.transferDeny, CallbackData: "tx:" + data}}}}
	b.d.Outbox.Notice(owner, func(ctx context.Context, c *tgate.Client) error {
		_, err := c.Send(ctx, owner, text, kb, false)
		return err
	}, func(err error) {
		if err != nil {
			b.mu.Lock()
			delete(b.transfers, u.ID)
			b.mu.Unlock()
		}
	})
	return w.transferAsked
}

func (b *Bot) onTransfer(ctx context.Context, q *tgate.CallbackQuery) {
	chat, msg := q.Message.Chat.ID, q.Message.MessageID
	b.answer(ctx, q.ID)
	cmd, arg, _ := strings.Cut(q.Data, ":")
	uidStr, toStr, _ := strings.Cut(arg, ":")
	userID, _ := strconv.ParseInt(uidStr, 10, 64)
	to, _ := strconv.ParseInt(toStr, 10, 64)
	w := wordsFor(b.lang(ctx))
	say := func(text string) {
		b.d.Outbox.Press(chat, "edit:"+strconv.FormatInt(chat, 10)+":"+strconv.FormatInt(msg, 10), func(ctx context.Context, c *tgate.Client) error {
			return c.Edit(ctx, chat, msg, html.EscapeString(text), nil)
		})
	}
	if userID <= 0 || to <= 0 {
		say(w.transferStale)
		return
	}
	tell := func(to int64, text string) {
		b.d.Outbox.Notice(to, func(ctx context.Context, c *tgate.Client) error {
			_, err := c.Send(ctx, to, html.EscapeString(text), nil, false)
			return err
		}, nil)
	}
	now := b.d.Now()
	owner, err := b.d.Backend.Owner(ctx, userID)
	b.mu.Lock()
	t, open := b.transfers[userID]
	if !open || t.to != to || now.After(t.until) || err != nil || owner != chat {
		b.mu.Unlock()
		say(w.transferStale)
		return
	}
	delete(b.transfers, userID)
	b.mu.Unlock()

	if cmd == "tx" {
		b.setTransferBlock(ctx, userID, to, transferRefuse, now)
	}
	u, err := b.d.Backend.User(ctx, userID)
	if err != nil {
		say(w.transferStale)
		return
	}
	if cmd == "tx" {
		say(fmt.Sprintf(w.transferDenied, u.Name))
		tell(to, w.transferDeniedNew)
		return
	}
	switch err := b.d.Backend.Transfer(ctx, userID, to); {
	case errors.Is(err, ErrLinkLimit):
		say(w.transferStale)
		tell(to, fmt.Sprintf(w.linkLimit, tgate.MaxLinks))
		return
	case err != nil:
		say(w.transferStale)
		return
	}
	say(fmt.Sprintf(w.transferDone, u.Name))
	b.freshMenu(to, fmt.Sprintf(w.transferNotice, u.Name))
}

func (b *Bot) subs(ctx context.Context, chat int64) ([]db.User, db.User, bool) {
	acc, err := b.d.Backend.Context(ctx, chat)
	list := acc.Links
	if err != nil || len(list) == 0 {
		return nil, db.User{}, false
	}
	cur := list[0]
	if acc.HasChat {
		for _, u := range list {
			if u.ID == acc.Chat.Current {
				cur = u
			}
		}
	}
	return list, cur, true
}

func (b *Bot) miniAppURL(ctx context.Context, cfg Config) string {
	return miniAppURL(ctx, b.d.Backend, cfg)
}

func miniAppURL(ctx context.Context, be Backend, cfg Config) string {
	if !cfg.MiniApp {
		return ""
	}
	return be.MiniAppURL(ctx)
}

func labelOf(cfg Config, action, def string) string {
	for _, btn := range cfg.Buttons {
		if btn.Action == action {
			return btn.Label
		}
	}
	return def
}
