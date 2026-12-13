package tgbot

import (
	"bytes"
	"context"
	"encoding/json"
	"html"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"mikanbot/internal/plus"
)

type compiledEmoji struct {
	src     *plus.Settings
	byFirst [256][]string
	ids     map[string]string
	any     bool
}

func buildCompiledEmoji(src *plus.Settings, m map[string]string) *compiledEmoji {
	ce := &compiledEmoji{src: src, ids: make(map[string]string, len(m))}
	keys := make([]string, 0, len(m))
	for raw, id := range m {
		k := strings.TrimSuffix(raw, "\uFE0F")
		if k == "" || id == "" {
			continue
		}
		if _, dup := ce.ids[k]; !dup {
			keys = append(keys, k)
		}
		ce.ids[k] = id
	}
	slices.SortFunc(keys, func(a, b string) int { return len(b) - len(a) })
	for _, k := range keys {
		b0 := k[0]
		ce.byFirst[b0] = append(ce.byFirst[b0], k)
		ce.any = true
	}
	return ce
}

type ext struct {
	set *plus.Store
	log *slog.Logger

	mu           sync.Mutex
	lc           *lookCtx
	loading      bool
	refused      time.Time
	refuse       string
	mediaRefused time.Time
	mediaRefuse  string

	texts     *words
	textsOf   *plus.Settings
	textsBase *words
	emoji     *compiledEmoji

	e        Extras
	auto     autoState
	bc       bcast
	answered answerSet
}

func (b *Bot) Plus(set *plus.Store, log *slog.Logger) {
	b.x = &ext{set: set, log: log}
	b.d.Client.Decorate(b.dress, b.x.onRefused)
	setWordsHook(b.x.words)
	set.Check(CheckTexts)
	set.OnChange(func(s *plus.Settings) {
		if b.d.Guard != nil {
			b.d.Guard.UpdateConfig(s.Guard)
		}
		if b.x != nil {
			b.x.mu.Lock()
			b.x.lc = nil
			b.x.refuse, b.x.refused = "", time.Time{}
			b.x.mediaRefuse, b.x.mediaRefused = "", time.Time{}
			b.x.mu.Unlock()
		}
	})
}

func (b *Bot) LastRefused() (string, time.Time) {
	if b.x == nil {
		return "", time.Time{}
	}
	b.x.mu.Lock()
	defer b.x.mu.Unlock()
	return b.x.refuse, b.x.refused
}

func (b *Bot) LastMediaError() (string, time.Time) {
	if b.x == nil {
		return "", time.Time{}
	}
	b.x.mu.Lock()
	defer b.x.mu.Unlock()
	return b.x.mediaRefuse, b.x.mediaRefused
}

func (b *Bot) ClearMediaError() {
	if b.x == nil {
		return
	}
	b.x.mu.Lock()
	b.x.mediaRefuse, b.x.mediaRefused = "", time.Time{}
	b.x.mu.Unlock()
}

func (x *ext) onRefused(method string, err error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if time.Since(x.refused) > time.Minute {
		x.log.Warn("telegram refused custom look, sent plain fallback", "method", method, "err", err)
	}
	x.refused, x.refuse = time.Now(), err.Error()
}

func (x *ext) onMediaRefused(kind string, err error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if time.Since(x.mediaRefused) > time.Minute && x.log != nil {
		x.log.Warn("telegram rejected screen media, sent text fallback", "kind", kind, "err", err)
	}
	x.mediaRefused, x.mediaRefuse = time.Now(), err.Error()
}

type lookCtx struct {
	at      time.Time
	w       *words
	urls    map[string]string
	support string
}

const lookCtxTTL = 30 * time.Second

func (b *Bot) lookContext() *lookCtx {
	x := b.x
	x.mu.Lock()
	lc, stale := x.lc, x.lc == nil || time.Since(x.lc.at) > lookCtxTTL
	if lc != nil && stale && !x.loading {
		x.loading = true
		go func() {
			next := b.readLookCtx()
			x.mu.Lock()
			x.lc, x.loading = next, false
			x.mu.Unlock()
		}()
	}
	x.mu.Unlock()
	if lc == nil {
		lc = b.readLookCtx()
		x.mu.Lock()
		x.lc = lc
		x.mu.Unlock()
	}
	return lc
}

func (b *Bot) readLookCtx() *lookCtx {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cfg := b.config(ctx)
	lc := &lookCtx{at: time.Now(), w: wordsFor(cfg.Lang), urls: map[string]string{}, support: b.menuSupport(ctx, cfg)}
	for _, mb := range cfg.Buttons {
		if mb.Action == "url" && mb.URL != "" {
			lc.urls[mb.URL] = mb.ID
		}
	}
	return lc
}

func (x *ext) compiledEmoji(set *plus.Settings) *compiledEmoji {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.emoji != nil && x.emoji.src == set {
		return x.emoji
	}
	ce := buildCompiledEmoji(set, set.Look.Emoji)
	x.emoji = ce
	return ce
}

var dressed = map[string]bool{
	"sendMessage": true, "editMessageText": true, "editMessageReplyMarkup": true,
	"sendPhoto": true, "editMessageCaption": true, "sendDocument": true, "sendAnimation": true, "sendVideo": true,
}

func (b *Bot) dress(method string, body []byte) ([]byte, bool) {
	if b.x == nil || !dressed[method] {
		return nil, false
	}
	set := b.x.set.Get()
	if !set.Look.On || (len(set.Look.Icons) == 0 && len(set.Look.Emoji) == 0) {
		return nil, false
	}
	hasMarkup := len(set.Look.Icons) > 0 && bytes.Contains(body, []byte(`"reply_markup"`))
	hasEmoji := len(set.Look.Emoji) > 0 && bytes.Contains(body, []byte(`"HTML"`))
	if !hasMarkup && !hasEmoji {
		return nil, false
	}
	var in map[string]any
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if dec.Decode(&in) != nil {
		return nil, false
	}
	changed := false
	if rm, ok := in["reply_markup"].(map[string]any); ok && len(set.Look.Icons) > 0 {
		lc := b.lookContext()
		rows, _ := rm["inline_keyboard"].([]any)
		for _, r := range rows {
			row, _ := r.([]any)
			for _, x := range row {
				if btn, ok := x.(map[string]any); ok {
					primary, fallback := lc.keys(btn)
					if dressButton(btn, primary, fallback, set) {
						changed = true
					}
				}
			}
		}
	}
	if pm, _ := in["parse_mode"].(string); pm == "HTML" && len(set.Look.Emoji) > 0 {
		ce := b.x.compiledEmoji(set)
		for _, f := range []string{"text", "caption"} {
			if t, ok := in[f].(string); ok {
				if nt := emojifyCompiled(t, ce); nt != t {
					in[f], changed = nt, true
				}
			}
		}
	}
	if !changed {
		return nil, false
	}
	out, err := json.Marshal(in)
	if err != nil {
		return nil, false
	}
	return out, true
}

func dressButton(btn map[string]any, primary, fallback string, set *plus.Settings) bool {
	var ic plus.Icon
	if primary != "" {
		ic = set.Look.Icons[primary]
	}
	if fallback != "" && fallback != primary {
		if fb, ok := set.Look.Icons[fallback]; ok {
			if ic.ID == "" {
				ic.ID = fb.ID
			}
			if ic.Style == "" {
				ic.Style = fb.Style
			}
		}
	}
	changed := false
	_, ownIcon := btn["icon_custom_emoji_id"]
	_, ownStyle := btn["style"]
	if ownIcon {
		ic.ID = ""
		if set.Look.StripEmoji {
			if t, _ := btn["text"].(string); t != "" {
				if s := StripLeadingEmoji(t); s != "" && s != t {
					btn["text"] = s
					changed = true
				}
			}
		}
	}
	if ownStyle {
		ic.Style = ""
	}
	if ic.ID != "" {
		btn["icon_custom_emoji_id"] = ic.ID
		changed = true
		if set.Look.StripEmoji {
			if t, _ := btn["text"].(string); t != "" {
				if s := StripLeadingEmoji(t); s != "" && s != t {
					btn["text"] = s
				}
			}
		}
	}
	if ic.Style != "" {
		btn["style"] = ic.Style
		changed = true
	}
	return changed
}

var codeKeys = map[string]string{
	"m": "home", "s": "sub", "d": "devices", "dp": "devices", "c": "connect", "qr": "qr", "r": "renew", "ru": "renew", "w": "subs",
	"b": "buy", "tr": "trial", "fp": "free", "x": "traffic", "xu": "traffic", "xk": "package",
	"e": "buy_device", "ep": "pay",
	"rl": "newlink", "rm": "remove", "rd": "confirm", "rn": "confirm", "du": "confirm", "ta": "confirm",
	"tx": "cancel", "dc": "device", "u": "subitem", "su": "subitem", "gc": "check",
	"py": "pay", "pn": "pay", "tp": "pay", "xp": "pay",
}

func payProviderKey(cmd, arg string) string {
	prov := arg
	switch cmd {
	case "ep":
		// ep:<userID>:<provider>[:d] or legacy ep:<provider>
		if _, rest, ok := strings.Cut(arg, ":"); ok {
			prov = rest
			if p, _, hasTail := strings.Cut(rest, ":"); hasTail {
				prov = p
			}
		}
	case "py", "pn", "xp":
		_, prov, _ = strings.Cut(arg, ":")
	case "tp":
		prov = arg
	default:
		return ""
	}
	switch prov {
	case "y":
		return "pay_card"
	case "s":
		return "pay_stars"
	case "c":
		return "pay_crypto"
	}
	return ""
}

func (lc *lookCtx) key(btn map[string]any) string {
	k, _ := lc.keys(btn)
	return k
}

func (lc *lookCtx) keys(btn map[string]any) (string, string) {
	text, _ := btn["text"].(string)
	w := lc.w
	switch text {
	case w.back:
		return "back", ""
	case w.cancel, w.transferDeny:
		return "cancel", ""
	case w.channelJoin:
		return "channel", ""
	case w.channelCheck:
		return "check", ""
	}
	if _, ok := btn["copy_text"].(map[string]any); ok {
		return "copy", ""
	}
	if cb, ok := btn["callback_data"].(string); ok {
		cb = strings.TrimPrefix(cb, freshCode+":")
		if rest, ok := strings.CutPrefix(cb, taggedCode+":"); ok {
			_, cb, _ = strings.Cut(rest, ":")
		}
		cmd, arg, _ := strings.Cut(cb, ":")
		switch cmd {
		case "p":
			return "page:" + arg, ""
		case "t", "tn":
			if strings.Contains(arg, ".") {
				return "term", ""
			}
			return "tariff", ""
		case "ep", "py", "pn", "tp", "xp":
			if pk := payProviderKey(cmd, arg); pk != "" {
				return pk, "pay"
			}
			return "pay", ""
		}
		return codeKeys[cmd], ""
	}
	if u, ok := btn["url"].(string); ok {
		payPrefix := strings.TrimSpace(strings.SplitN(w.payButton, "%", 2)[0])
		switch {
		case u == lc.support:
			return "support", ""
		case lc.urls[u] != "":
			return "btn:" + lc.urls[u], ""
		case payPrefix != "" && strings.HasPrefix(text, payPrefix):
			return "payurl", ""
		}
		return "", ""
	}
	if wa, ok := btn["web_app"].(map[string]any); ok {
		if u, _ := wa["url"].(string); strings.HasSuffix(u, "#promocodes") {
			return "promo", ""
		}
		return "app", ""
	}
	return "", ""
}

func StripLeadingEmoji(s string) string {
	i := 0
	for i < len(s) {
		r, n := utf8.DecodeRuneInString(s[i:])
		if !isEmojiPart(r) {
			break
		}
		i += n
	}
	if i == 0 {
		return s
	}
	rest := strings.TrimLeftFunc(s[i:], unicode.IsSpace)
	if rest == "" {
		return s
	}
	return rest
}

func isEmojiPart(r rune) bool {
	if r == 0x2713 { // keep plain checkmark ✓ (used to mark the currently selected subscription)
		return false
	}
	switch {
	case r == 0x200D, r == 0xFE0F, r == 0xFE0E, r == 0x20E3:
		return true
	case r >= 0x1F000 && r <= 0x1FAFF, r >= 0x2600 && r <= 0x27BF, r >= 0x2B00 && r <= 0x2BFF,
		r >= 0x2300 && r <= 0x23FF, r >= 0x2190 && r <= 0x21FF, r >= 0x25A0 && r <= 0x25FF,
		r >= 0xE0020 && r <= 0xE007F, r == 0x00A9, r == 0x00AE, r == 0x203C, r == 0x2049, r == 0x2122, r == 0x2139:
		return true
	}
	return false
}

// Emojify replaces plain emojis outside HTML tags/code/tg-emoji with Telegram custom emojis.
func Emojify(s string, m map[string]string) string {
	if len(m) == 0 || s == "" {
		return s
	}
	return emojifyCompiled(s, buildCompiledEmoji(nil, m))
}

func emojifyCompiled(s string, ce *compiledEmoji) string {
	if ce == nil || !ce.any || s == "" {
		return s
	}
	// Fast scan: if no byte in s can start any configured emoji, return s with zero allocations.
	possible := false
	for i := 0; i < len(s); i++ {
		if len(ce.byFirst[s[i]]) > 0 {
			possible = true
			break
		}
	}
	if !possible {
		return s
	}
	var out strings.Builder
	out.Grow(len(s) + 64)
	skip := 0
	replaced := false
	for i := 0; i < len(s); {
		if s[i] == '<' {
			j := strings.IndexByte(s[i:], '>')
			if j < 0 {
				out.WriteString(s[i:])
				break
			}
			tag := s[i : i+j+1]
			name := ""
			if f := strings.Fields(strings.Trim(tag, "<>/")); len(f) > 0 {
				name = strings.ToLower(f[0])
			}
			if name == "code" || name == "pre" || name == "tg-emoji" {
				if strings.HasPrefix(tag, "</") {
					skip = max(0, skip-1)
				} else if !strings.HasSuffix(tag, "/>") {
					skip++
				}
			}
			out.WriteString(tag)
			i += j + 1
			continue
		}
		if skip == 0 {
			if cand := ce.byFirst[s[i]]; len(cand) > 0 {
				matched := false
				for _, k := range cand {
					if strings.HasPrefix(s[i:], k) {
						content := k
						nextIdx := i + len(k)
						if strings.HasPrefix(s[nextIdx:], "\uFE0F") {
							content += "\uFE0F"
							nextIdx += len("\uFE0F")
						}
						// Never split ZWJ sequences, keycaps, or Fitzpatrick skin-tone modifiers.
						if nextIdx < len(s) {
							nextRune, _ := utf8.DecodeRuneInString(s[nextIdx:])
							if nextRune == 0x200D || nextRune == 0x20E3 || (nextRune >= 0x1F3FB && nextRune <= 0x1F3FF) {
								continue
							}
						}
						out.WriteString(`<tg-emoji emoji-id="`)
						out.WriteString(html.EscapeString(ce.ids[k]))
						out.WriteString(`">`)
						out.WriteString(content)
						out.WriteString(`</tg-emoji>`)
						i += len(content)
						matched = true
						replaced = true
						break
					}
				}
				if matched {
					continue
				}
			}
		}
		_, n := utf8.DecodeRuneInString(s[i:])
		out.WriteString(s[i : i+n])
		i += n
	}
	if !replaced {
		return s
	}
	return out.String()
}
