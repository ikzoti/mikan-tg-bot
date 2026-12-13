package tgbot

import (
	"context"
	"errors"
	"html"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"mikanbot/internal/db"
	"mikanbot/internal/plus"
	"mikanbot/internal/tgate"
)

const (
	treeCode   = "k"
	freshCode  = "kn"
	taggedCode = "kt"
)

type Extras struct {
	Menu       *plus.Doc[plus.Menu]
	Auto       *plus.Doc[plus.Auto]
	Chats      *plus.Chats
	Users      *plus.Users
	Broadcasts *plus.Broadcasts
	Stats      *plus.Stats
}

func (b *Bot) PlusExtras(e Extras) {
	if b.x == nil {
		return
	}
	b.x.e = e
	if e.Chats != nil {
		b.d.Outbox.OnGone(e.Chats.Blocked)
	}
}

type subsOf struct {
	list   []db.User
	u      db.User
	ok     bool
	n      int
	link   string
	tariff string
}

func (s subsOf) status(now time.Time) string {
	if !s.ok {
		return "none"
	}
	if s.u.Status == "disabled" {
		return "disabled"
	}
	if s.u.Status == "expired" || s.u.ExpiresAt.Valid && s.u.ExpiresAt.Int64 <= now.Unix() {
		return "expired"
	}
	return "active"
}

func (s subsOf) count() int { return max(len(s.list), s.n) }

func (b *Bot) actionAllowed(a plus.Action, s subsOf, now time.Time) bool {
	if a.Status != "" && a.Status != s.status(now) {
		return false
	}
	if len(a.Tariffs) > 0 && !slices.Contains(a.Tariffs, s.tariff) {
		return false
	}
	switch a.Subs {
	case "one":
		if !s.ok || s.count() != 1 {
			return false
		}
	case "many":
		if !s.ok || s.count() < 2 {
			return false
		}
	}
	return true
}

func (b *Bot) screenRoot(m *plus.Menu, s subsOf, now time.Time) string {
	if !s.ok {
		return m.Welcome
	}
	if m.Expired != "" && s.status(now) == "expired" {
		return m.Expired
	}
	return m.Main
}

// canOpenScreen verifies that targetID is reachable for the subscriber's current state/tariff/sub count
// (either from their permitted menu root or via a matching button in active automations/builtins/hooks),
// preventing crafted k:<id> callbacks from bypassing Welcome/Expired isolation or Status/Tariffs/Subs gates.
func (b *Bot) canOpenScreen(ctx context.Context, m *plus.Menu, targetID string, s subsOf, now time.Time) bool {
	root := b.screenRoot(m, s, now)
	if targetID == root {
		return true
	}
	// Load tariff once lazily if any screen/automation button filters by tariff.
	tariffLoaded := false
	ensureTariff := func(rows [][]plus.Action) {
		if !tariffLoaded && s.ok && needsTariff(rows) {
			s.tariff = b.tariffName(ctx, s.u.TariffID.Int64, s.u.TariffID.Valid)
			tariffLoaded = true
		}
	}
	visited := map[string]bool{}
	queue := []string{}
	if root != "" {
		visited[root] = true
		queue = append(queue, root)
	}
	// Also seed screens reachable via permitted buttons in active automations/hooks/builtins.
	if b.x != nil && b.x.e.Auto != nil {
		auto := b.x.e.Auto.Get()
		seedRows := func(rows [][]plus.Action) {
			ensureTariff(rows)
			for _, r := range rows {
				for _, a := range r {
					if a.Do == "screen" && a.To != "" && !visited[a.To] && b.actionAllowed(a, s, now) {
						visited[a.To] = true
						queue = append(queue, a.To)
					}
				}
			}
		}
		for _, r := range auto.Rules {
			if r.On {
				seedRows(r.Message.Rows)
			}
		}
		for _, h := range auto.Hooks {
			if h.On {
				seedRows(h.Message.Rows)
			}
		}
		for _, bi := range auto.Builtin {
			if bi.Mode == "own" {
				seedRows(bi.Message.Rows)
			}
		}
	}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur == targetID {
			return true
		}
		sc, ok := m.Screen(cur)
		if !ok {
			continue
		}
		ensureTariff(sc.Rows)
		for _, r := range sc.Rows {
			for _, a := range r {
				if a.Do == "screen" && a.To != "" && !visited[a.To] && b.actionAllowed(a, s, now) {
					if a.To == targetID {
						return true
					}
					visited[a.To] = true
					queue = append(queue, a.To)
				}
			}
		}
	}
	return false
}

func (b *Bot) treeFor(ctx context.Context, cfg Config, w *words, chat int64, cmd, arg, notice string, s subsOf) (menuPage, bool) {
	if b.x == nil || b.x.e.Menu == nil {
		return menuPage{}, false
	}
	m := b.x.e.Menu.Get()
	if !m.Active() {
		return menuPage{}, false
	}
	now := b.d.Now()
	if cmd == treeCode {
		id, from, _ := strings.Cut(arg, ":")
		if sc, ok := m.Screen(id); ok && b.canOpenScreen(ctx, m, sc.ID, s, now) {
			return b.drawTree(ctx, cfg, w, chat, m, sc, from, notice, s)
		}
		cmd = "m"
	}
	if cmd != "m" && cmd != "" {
		return menuPage{}, false
	}
	root := b.screenRoot(m, s, now)
	if sc, ok := m.Screen(root); ok {
		return b.drawTree(ctx, cfg, w, chat, m, sc, "", notice, s)
	}
	return menuPage{}, false
}

func (b *Bot) drawTree(ctx context.Context, cfg Config, w *words, chat int64, m *plus.Menu, sc plus.Screen, from, notice string, s subsOf) (menuPage, bool) {
	vars := b.chatVars(ctx, w, chat, s)
	many := s.ok && s.count() > 1
	text := sc.Text
	if many && sc.TextMany != "" {
		text = sc.TextMany
	}
	media := sc.Media
	if many && sc.MediaMany != nil {
		media = sc.MediaMany
	}
	switch {
	case text == "" && media == nil && sc.ID == m.Main && s.ok:
		text = pick(cfg.Texts.Main, w.main)
	case text == "" && media == nil && sc.ID == m.Welcome:
		text = pick(cfg.Texts.Welcome, w.welcome)
	case text == "" && media == nil:
		text = "{brand}"
	}
	if strings.Contains(text, "{pools}") {
		var pl []string
		if s.ok {
			pl = b.poolLines(ctx, w, s.u.ID)
		}
		text = expandPoolLines(text, pl, vars)
	}
	out := render(text, vars)
	if notice != "" {
		out = html.EscapeString(notice) + "\n\n" + out
	}
	if media != nil {
		plain := html.UnescapeString(htmlTagRe.ReplaceAllString(out, ""))
		if utf16Len(plain) > telegramMaxCaptionUTF16 {
			media = nil
		}
	}
	s.link = vars["link"]
	if needsTariff(sc.Rows) && s.ok {
		s.tariff = b.tariffName(ctx, s.u.TariffID.Int64, s.u.TariffID.Valid)
	}
	rows := b.actionRows(ctx, cfg, w, chat, sc.Rows, sc.ID, false, "", s)
	root := sc.ID == m.Main || sc.ID == m.Welcome || sc.ID == m.Expired
	if (sc.ID == m.Main || sc.ID == m.Expired) && s.ok && s.count() > 1 && !hasDoing(sc.Rows, "subs") && !b.subsInSub() {
		rows = append(rows, []tgate.Button{{Text: subsLabel(w, s.count()), CallbackData: "w"}})
	}
	if sc.Back && !root {
		back := "m"
		if _, ok := m.Screen(from); ok && from != sc.ID && from != m.Main && from != m.Welcome && from != m.Expired {
			back = treeCode + ":" + from
		}
		rows = append(rows, []tgate.Button{{Text: w.back, CallbackData: back}})
	}
	if len(rows) == 0 {
		return menuPage{text: out, media: media}, true
	}
	return menuPage{text: out, media: media, kb: &tgate.Keyboard{InlineKeyboard: rows}}, true
}

func hasDoing(rows [][]plus.Action, do string) bool {
	for _, r := range rows {
		for _, a := range r {
			if a.Do == do {
				return true
			}
		}
	}
	return false
}

func subsLabel(w *words, n int) string { return w.subscriptions + " (" + strconv.Itoa(n) + ")" }

func (b *Bot) chatVars(ctx context.Context, w *words, chat int64, s subsOf) map[string]string {
	var vars map[string]string
	if s.ok {
		vars = b.vars(ctx, w, s.u, b.d.Now())
	} else {
		vars = map[string]string{"brand": b.brand(ctx)}
	}
	vars["tg_id"] = strconv.FormatInt(chat, 10)
	vars["first_name"] = b.firstName(chat)
	if s.ok {
		vars["subs_count"] = strconv.Itoa(s.count())
	} else {
		vars["subs_count"] = ""
	}
	return vars
}

func (b *Bot) firstName(chat int64) string {
	if b.x != nil && b.x.e.Chats != nil {
		if ch, ok := b.x.e.Chats.Get(chat); ok {
			return ch.Name
		}
	}
	return ""
}

func (b *Bot) actionRows(ctx context.Context, cfg Config, w *words, chat int64, rows [][]plus.Action, cur string, fresh bool, tag string, s subsOf) [][]tgate.Button {
	var out [][]tgate.Button
	for _, r := range rows {
		var row []tgate.Button
		for _, a := range r {
			if btn, ok := b.actionButton(ctx, cfg, w, chat, a, cur, fresh, tag, s); ok {
				row = append(row, btn)
			}
		}
		if len(row) > 0 {
			out = append(out, row)
		}
	}
	return out
}

func (b *Bot) actionButton(ctx context.Context, cfg Config, w *words, chat int64, a plus.Action, cur string, fresh bool, tag string, s subsOf) (tgate.Button, bool) {
	label := a.Label
	if s.ok && s.count() > 1 && a.LabelMany != "" {
		label = a.LabelMany
	}
	if strings.Contains(label, "{subs_count}") {
		cnt := ""
		if s.ok {
			cnt = strconv.Itoa(s.count())
		}
		label = strings.ReplaceAll(label, "{subs_count}", cnt)
	}
	if a.Icon != "" && b.x != nil && b.x.set.Get().Look.StripEmoji {
		if stripped := StripLeadingEmoji(label); stripped != "" {
			label = stripped
		}
	}
	btn := tgate.Button{Text: label, Icon: a.Icon, Style: a.Style}
	if a.Status != "" && a.Status != s.status(b.d.Now()) || len(a.Tariffs) > 0 && !slices.Contains(a.Tariffs, s.tariff) {
		return btn, false
	}
	switch a.Subs {
	case "one":
		if !s.ok || s.count() != 1 {
			return btn, false
		}
	case "many":
		if !s.ok || s.count() < 2 {
			return btn, false
		}
	}
	code := ""
	switch a.Do {
	case "screen":
		if b.x == nil || b.x.e.Menu == nil {
			return btn, false
		}
		if _, ok := b.x.e.Menu.Get().Screen(a.To); !ok {
			return btn, false
		}
		code = treeCode + ":" + a.To
		if cur != "" && !fresh {
			code += ":" + cur
		}
	case "menu":
		code = "m"
	case "sub", "devices", "connect", "renew":
		if !s.ok {
			return btn, false
		}
		code = map[string]string{"sub": "s", "devices": "d", "connect": "c", "renew": "r"}[a.Do]
	case "traffic":
		if !s.ok || !fresh && len(b.packageOffers(ctx, s.u.ID)) == 0 {
			return btn, false
		}
		code = "x"
	case "buy_device":
		if !s.ok {
			return btn, false
		}
		if !fresh {
			if _, _, ok := b.deviceOffer(ctx, s.u.ID); !ok {
				return btn, false
			}
		}
		code = "e"
	case "subs":
		if !s.ok || s.count() < 2 {
			return btn, false
		}
		code = "w"
	case "buy":
		if !b.canBuyNew(ctx) {
			return btn, false
		}
		code = "b"
	case "trial":
		if fresh {
			if s.ok {
				return btn, false
			}
		} else if shop := b.d.Backend.Shop(); !shop.TrialOpen(ctx, chat) {
			if _, _, paid := shop.TrialOffer(ctx, chat); !paid {
				return btn, false
			}
		}
		code = "tr"
	case "free":
		if !fresh {
			if _, ok := b.freeButton(ctx, cfg, w, chat); !ok {
				return btn, false
			}
		}
		code = "fp"
	case "support":
		sup := b.supportURL(ctx)
		if sup == "" {
			return btn, false
		}
		btn.URL = sup
		return btn, true
	case "app", "promo":
		u := b.miniAppURL(ctx, cfg)
		if u == "" {
			return btn, false
		}
		if a.Do == "promo" {
			u += "#promocodes"
		}
		btn.WebApp = &tgate.WebApp{URL: u}
		return btn, true
	case "copy":
		if !s.ok || !canCopy(s.link) {
			return btn, false
		}
		btn.CopyText = &tgate.CopyText{Text: s.link}
		return btn, true
	case "qr":
		if !s.ok || !canQR(s.link) {
			return btn, false
		}
		code = "qr"
	case "url":
		btn.URL = plus.ActionURL(a.URL, s.link, chat)
		if btn.URL == "" {
			return btn, false
		}
		return btn, true
	default:
		return btn, false
	}
	switch {
	case fresh && tag != "":
		code = taggedCode + ":" + tag + ":" + code
	case fresh:
		code = freshCode + ":" + code
	}
	btn.CallbackData = code
	return btn, len(code) <= 64
}

func (b *Bot) onFresh(ctx context.Context, q *tgate.CallbackQuery, data string) {
	chat := q.Message.Chat.ID
	b.answer(ctx, q.ID)
	if !b.d.Guard.AllowFreshButton(chat) {
		return
	}
	cfg := b.config(ctx)
	screen, notice := b.act(ctx, cfg, chat, data)
	page := b.screen(ctx, cfg, chat, screen, notice)
	b.d.Outbox.Reply(chat, "menu:"+strconv.FormatInt(chat, 10), 1, func(ctx context.Context, c *tgate.Client) error {
		return b.replaceMenu(ctx, c, chat, page)
	})
}

func (b *Bot) seen(up tgate.Update) {
	if b.x == nil || b.x.e.Chats == nil {
		return
	}
	switch {
	case up.Message != nil && up.Message.From != nil:
		text := strings.TrimSpace(up.Message.Text)
		start := text == "/start" || strings.HasPrefix(text, "/start ")
		b.x.e.Chats.Seen(up.Message.From.ID, up.Message.From.FirstName, start)
	case up.CallbackQuery != nil:
		b.x.e.Chats.Seen(up.CallbackQuery.From.ID, up.CallbackQuery.From.FirstName, false)
	}
}

func (b *Bot) AnswerAll(ctx context.Context, ups []tgate.Update) {
	perChat := make(map[int64]int, len(ups))
	for _, up := range ups {
		q := up.CallbackQuery
		if q == nil || q.Message == nil || q.From.IsBot || !isPrivateChat(q.Message.Chat) {
			continue
		}
		chatID := q.Message.Chat.ID
		if perChat[chatID] >= 3 {
			continue
		}
		if b.d.Guard != nil && b.d.Guard.IsRateLimited(chatID) {
			continue
		}
		perChat[chatID]++
		b.answer(ctx, q.ID)
	}
}

type answerSet struct {
	sync.Mutex
	ids    map[string]time.Time
	lastGC time.Time
}

const maxAnsweredIDs = 5000

func (b *Bot) firstAnswer(id string) bool {
	if b.x == nil {
		return true
	}
	a := &b.x.answered
	a.Lock()
	defer a.Unlock()
	if a.ids == nil {
		a.ids = map[string]time.Time{}
	}
	now := time.Now()
	if _, ok := a.ids[id]; ok {
		return false
	}
	if len(a.ids) > 2000 && now.Sub(a.lastGC) >= time.Minute {
		a.lastGC = now
		for k, at := range a.ids {
			if now.Sub(at) > 5*time.Minute {
				delete(a.ids, k)
			}
		}
	}
	if len(a.ids) >= maxAnsweredIDs {
		for k := range a.ids {
			delete(a.ids, k)
			break
		}
	}
	a.ids[id] = now
	return true
}

func (b *Bot) answerNow(ctx context.Context, id string) {
	err := b.d.Client.Answer(ctx, id, "")
	var ae *tgate.APIError
	if err != nil && !errors.As(err, &ae) && ctx.Err() == nil {
		t := time.NewTimer(500 * time.Millisecond)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
		err = b.d.Client.Answer(ctx, id, "")
	}
	if err != nil && ctx.Err() == nil {
		if b.x != nil {
			b.x.auto.warn(b.d.Log, "telegram: press not answered", "err", err)
		} else {
			b.d.Log.Warn("telegram: press not answered", "err", err)
		}
	}
}

// onTagged counts unique & total presses for validated tags only (after fresh-button throttle),
// then opens the target screen.
func (b *Bot) onTagged(ctx context.Context, q *tgate.CallbackQuery, rest string) {
	chat := q.Message.Chat.ID
	b.answer(ctx, q.ID)
	if !b.d.Guard.AllowFreshButton(chat) {
		return
	}
	tag, data, _ := strings.Cut(rest, ":")
	if b.x != nil && b.x.e.Stats != nil && plus.ValidStatTag(tag) {
		b.x.e.Stats.Pressed(tag, chat)
	}
	cfg := b.config(ctx)
	screen, notice := b.act(ctx, cfg, chat, data)
	page := b.screen(ctx, cfg, chat, screen, notice)
	b.d.Outbox.Reply(chat, "menu:"+strconv.FormatInt(chat, 10), 1, func(ctx context.Context, c *tgate.Client) error {
		return b.replaceMenu(ctx, c, chat, page)
	})
}

func canCopy(link string) bool { return tgate.SafeURL(link) && utf8.RuneCountInString(link) <= 256 }
func canQR(link string) bool   { return tgate.SafeURL(link) && len(link) <= 2953 }

func needsTariff(rows [][]plus.Action) bool {
	for _, row := range rows {
		for _, a := range row {
			if len(a.Tariffs) > 0 {
				return true
			}
		}
	}
	return false
}
