package tgbot

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mikanbot/internal/billing"
	"mikanbot/internal/db"
	"mikanbot/internal/domain"
	"mikanbot/internal/guard"
	"mikanbot/internal/plus"
	"mikanbot/internal/plus/plustest"
	"mikanbot/internal/tgate"
)

type stubShop struct {
	deviceOffer   billing.DeviceOffer
	deviceAvail   billing.Available
	hasDevice     bool
	devicePayment db.Payment
}

func (stubShop) Config(context.Context) billing.Config                                             { return billing.Config{} }
func (stubShop) Offers(context.Context) ([]billing.Offer, billing.Available, error)               { return nil, billing.Available{}, nil }
func (stubShop) AddonName(context.Context, string, string) string                                  { return "" }
func (stubShop) Invoice(context.Context, billing.InvoiceRequest) (db.Payment, error)              { return db.Payment{}, nil }
func (stubShop) PackageOffers(context.Context, int64) ([]billing.PackageOffer, billing.Available, error) {
	return nil, billing.Available{}, nil
}
func (stubShop) PackageInvoice(context.Context, billing.PackageRequest) (db.Payment, error) {
	return db.Payment{}, nil
}
func (s stubShop) DeviceOfferFor(context.Context, int64) (billing.DeviceOffer, billing.Available, bool, error) {
	return s.deviceOffer, s.deviceAvail, s.hasDevice, nil
}
func (s stubShop) DeviceInvoice(context.Context, billing.DeviceRequest) (db.Payment, error) {
	return s.devicePayment, nil
}
func (stubShop) TrialTariff(context.Context) (db.Tariff, bool)                             { return db.Tariff{}, false }
func (stubShop) TrialOpen(context.Context, int64) bool                                     { return false }
func (stubShop) TrialAllowed(context.Context, int64) bool                                  { return false }
func (stubShop) Trial(context.Context, int64) (db.User, error)                             { return db.User{}, nil }
func (stubShop) TrialOffer(context.Context, int64) (billing.TrialOffer, billing.Available, bool) {
	return billing.TrialOffer{}, billing.Available{}, false
}
func (stubShop) TrialInvoice(context.Context, int64, string) (db.Payment, error) { return db.Payment{}, nil }
func (stubShop) FreeOffer(context.Context, int64) (billing.FreeOffer, bool)      { return billing.FreeOffer{}, false }
func (stubShop) FreePlan(context.Context, int64) (db.User, error)                { return db.User{}, nil }

type stubBackend struct {
	addrCalls atomic.Int64
	linkCalls atomic.Int64
	pools     []Pool
	shop      stubShop
}

func (s *stubBackend) Config(context.Context) Config                          { return Default("ru") }
func (s *stubBackend) Brand(context.Context) string                           { return "TestVPN" }
func (s *stubBackend) SupportURL(context.Context) string                      { return "https://t.me/support" }
func (s *stubBackend) SubURL(context.Context, db.User) string                 { return "https://sub.example/abc" }
func (s *stubBackend) MiniAppURL(context.Context) string                      { return "" }
func (s *stubBackend) Member(context.Context, string, int64, bool) (bool, error) { return true, nil }
func (s *stubBackend) Context(context.Context, int64) (Account, error)        { return Account{}, nil }
func (s *stubBackend) Chat(context.Context, int64) (db.TgChat, error)         { return db.TgChat{}, nil }
func (s *stubBackend) SetMenu(context.Context, int64, int64) error            { return nil }
func (s *stubBackend) SetCurrent(context.Context, int64, int64) error         { return nil }
func (s *stubBackend) UserOfCode(context.Context, string) (int64, error) {
	s.linkCalls.Add(1)
	return 0, tgate.ErrLinkInvalid
}
func (s *stubBackend) UserOfAddress(context.Context, string) (int64, bool) {
	s.addrCalls.Add(1)
	return 0, false
}
func (s *stubBackend) Link(context.Context, int64, int64) (Linked, error) { return Linked{}, nil }
func (s *stubBackend) Owner(context.Context, int64) (int64, error)        { return 0, nil }
func (s *stubBackend) Transfer(context.Context, int64, int64) error       { return nil }
func (s *stubBackend) Unlink(context.Context, int64) error                { return nil }
func (s *stubBackend) User(context.Context, int64) (db.User, error)       { return db.User{}, nil }
func (s *stubBackend) GrantsLeft(context.Context, int64, time.Time) (domain.GrantsLeft, error) {
	return domain.GrantsLeft{}, nil
}
func (s *stubBackend) Pools(context.Context, int64, time.Time) ([]Pool, error)     { return s.pools, nil }
func (s *stubBackend) DeviceBinding(context.Context) bool                           { return false }
func (s *stubBackend) DeviceCount(context.Context, int64) (int64, error)            { return 0, nil }
func (s *stubBackend) Devices(context.Context, int64) ([]db.BoundDevice, error)     { return nil, nil }
func (s *stubBackend) DeviceTraffic(context.Context, int64) (map[int64]int64, error) { return nil, nil }
func (s *stubBackend) UnbindState(context.Context, int64) (domain.UnbindState, error) {
	return domain.UnbindState{}, nil
}
func (s *stubBackend) Unbind(context.Context, int64, int64) error { return nil }
func (s *stubBackend) ReissueState(context.Context, int64) (domain.ReissueState, error) {
	return domain.ReissueState{}, nil
}
func (s *stubBackend) Reissue(context.Context, int64) error             { return nil }
func (s *stubBackend) Shop() Shop                                       { return s.shop }
func (s *stubBackend) Tariff(context.Context, int64) (db.Tariff, error) { return db.Tariff{}, nil }

func fakeTGServer(t *testing.T, onSend func()) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if onSend != nil && r.URL.Path == "/bottok/sendMessage" {
			onSend()
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/bottok/getMe" {
			_, _ = w.Write([]byte(`{"ok":true,"result":{"id":1,"is_bot":true,"first_name":"Bot"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":10}}`))
	}))
}

func TestBotIgnoresGroupChatsAndThrottlesLinkBruteforce(t *testing.T) {
	var sent atomic.Int64
	tgSrv := fakeTGServer(t, func() { sent.Add(1) })
	defer tgSrv.Close()

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	client := tgate.NewClient(tgSrv.URL, "tok", nil)
	out := tgate.NewOutbox(client, tgate.DefaultLimits, time.Now, func(int64) {}, func(error) {})
	be := &stubBackend{}
	g := guard.New(guard.Config{Enabled: true, MsgRate: 100, MsgBurst: 50, LinkMaxAttempts: 2, LinkWindowMin: 10}, time.Now)
	var wg sync.WaitGroup
	bot := New(Deps{Backend: be, Client: client, Outbox: out, Go: wg.Go, Log: log, Now: time.Now, Guard: g})

	// 1. Group chat message must be dropped before touching backend.
	bot.Update(context.Background(), tgate.Update{
		Message: &tgate.Message{
			MessageID: 1,
			Chat:      tgate.Chat{ID: -10012345, Type: "supergroup"},
			From:      &tgate.User{ID: 77, FirstName: "Bob"},
			Text:      "/start secretcode",
		},
	})
	if m := g.Snapshot(); m.DroppedNonPrivate != 1 {
		t.Fatalf("DroppedNonPrivate = %d, want 1", m.DroppedNonPrivate)
	}
	if be.linkCalls.Load() != 0 {
		t.Fatalf("group message should not invoke UserOfCode")
	}

	// 2. Private chat link brute-force should stop after 2 attempts.
	for i := range 5 {
		bot.Update(context.Background(), tgate.Update{
			Message: &tgate.Message{
				MessageID: int64(i + 2),
				Chat:      tgate.Chat{ID: 77, Type: "private"},
				From:      &tgate.User{ID: 77, FirstName: "Bob"},
				Text:      "/start guess" + string(rune('a'+i)),
			},
		})
	}
	if be.linkCalls.Load() != 2 {
		t.Fatalf("linkCalls = %d, want 2 (anti-bruteforce)", be.linkCalls.Load())
	}
	if g.Snapshot().LinkThrottled != 3 {
		t.Fatalf("LinkThrottled = %d, want 3", g.Snapshot().LinkThrottled)
	}
	wg.Wait()
}

func TestBroadcastTariffFilterAndInstantCancel(t *testing.T) {
	var sent atomic.Int64
	tgSrv := fakeTGServer(t, func() {
		sent.Add(1)
		time.Sleep(15 * time.Millisecond)
	})
	defer tgSrv.Close()

	_, kvSrv := plustest.NewKV("tok")
	defer kvSrv.Close()
	kv := plus.NewKV(kvSrv.URL+"/panel/v2", "tok", nil)

	// Fake users endpoint returning Pro and Basic subscribers.
	userSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var subs []plus.Sub
		for i := int64(1); i <= 40; i++ {
			tg := 1000 + i
			tariff := "Basic"
			if i%2 == 0 {
				tariff = "Pro"
			}
			subs = append(subs, plus.Sub{ID: i, Name: "u", State: "active", TariffName: tariff, TgID: &tg})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"users": subs, "next": nil})
	}))
	defer userSrv.Close()

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	client := tgate.NewClient(tgSrv.URL, "tok", nil)
	lim := tgate.Limits{Total: 100, Bulk: 20, PerChat: 10, Burst: 10, Workers: 2, MaxTries: 2}
	out := tgate.NewOutbox(client, lim, time.Now, func(int64) {}, func(error) {})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go out.Run(ctx)

	var wg sync.WaitGroup
	bot := New(Deps{Backend: &stubBackend{}, Client: client, Outbox: out, Go: wg.Go, Log: log, Now: time.Now, KV: kv})
	set := plus.NewStore(kv, log)
	bot.Plus(set, log)

	chats := plus.NewChats(kv, log, time.Now)
	_ = chats.Load(ctx)
	users := plus.NewUsers(userSrv.URL, "tok", log)
	if err := users.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	bcasts := plus.NewBroadcasts(kv)
	stats := plus.NewStats(kv, log, time.Now)
	bot.PlusExtras(Extras{
		Menu:       plus.NewMenu(kv, log),
		Auto:       plus.NewAuto(kv, log, time.Now),
		Chats:      chats,
		Users:      users,
		Broadcasts: bcasts,
		Stats:      stats,
	})

	// Tariff filter must select exactly 20 Pro users out of 40.
	est, err := bot.AudienceEstimate("active", []string{"Pro"})
	if err != nil {
		t.Fatal(err)
	}
	if est != 20 {
		t.Fatalf("AudienceEstimate(active, [Pro]) = %d, want 20", est)
	}

	// Start broadcast and cancel almost immediately — purged bulk jobs must prevent sending all 20.
	go bot.BroadcastRun(ctx)
	_, err = bot.StartBroadcast(ctx, plus.Broadcast{
		Audience: "active",
		Tariffs:  []string{"Pro"},
		Message:  plus.Message{Text: "Promo for Pro!"},
	})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if _, err := bot.CancelBroadcast(ctx); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	if got := sent.Load(); got >= 20 {
		t.Fatalf("instant cancel failed: sent %d of 20 messages", got)
	}
}

func TestBotIgnoresOtherBotsAndDoesNotAnswerRateLimitedCallbacks(t *testing.T) {
	var answers atomic.Int64
	tgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bottok/answerCallbackQuery" {
			answers.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
	}))
	defer tgSrv.Close()

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	client := tgate.NewClient(tgSrv.URL, "tok", nil)
	out := tgate.NewOutbox(client, tgate.DefaultLimits, time.Now, func(int64) {}, func(error) {})
	be := &stubBackend{}
	g := guard.New(guard.Config{Enabled: true, MsgRate: 1, MsgBurst: 1, TransferCooldownHours: 1}, time.Now)
	var wg sync.WaitGroup
	bot := New(Deps{Backend: be, Client: client, Outbox: out, Go: wg.Go, Log: log, Now: time.Now, Guard: g})

	// 1. Messages & callbacks from other bots must be ignored completely.
	bot.Update(context.Background(), tgate.Update{
		Message: &tgate.Message{
			MessageID: 1,
			Chat:      tgate.Chat{ID: 500, Type: "private"},
			From:      &tgate.User{ID: 500, IsBot: true, FirstName: "OtherBot"},
			Text:      "/start probe123",
		},
	})
	if be.linkCalls.Load() != 0 {
		t.Fatal("bot sender should not reach UserOfCode")
	}

	// 2. Exhaust rate limit for user 777, then verify AnswerAll and Update skip answerCallbackQuery.
	if !g.AllowInteraction(777) {
		t.Fatal("first token should succeed")
	}
	ups := []tgate.Update{
		{CallbackQuery: &tgate.CallbackQuery{ID: "cb-bot", From: tgate.User{ID: 888, IsBot: true}, Message: &tgate.Message{Chat: tgate.Chat{ID: 888, Type: "private"}}, Data: "m"}},
		{CallbackQuery: &tgate.CallbackQuery{ID: "cb-limited", From: tgate.User{ID: 777}, Message: &tgate.Message{Chat: tgate.Chat{ID: 777, Type: "private"}}, Data: "m"}},
	}
	bot.AnswerAll(context.Background(), ups)
	for _, up := range ups {
		bot.Update(context.Background(), up)
	}
	wg.Wait()
	if got := answers.Load(); got != 0 {
		t.Fatalf("expected 0 answerCallbackQuery calls for bot/rate-limited users, got %d", got)
	}

	// 3. TransferCooldownHours == 1 must actually enforce the cooldown (was bypassed by > 1 bug).
	now := time.Now()
	w := wordsFor("ru")
	u := db.User{ID: 42, Name: "Sub"}
	_ = bot.askOwner(context.Background(), w, 900, "Alice", u, 901)
	if !bot.isTransferBlocked(context.Background(), 42, 900, now.Add(30*time.Minute)) {
		t.Fatal("TransferCooldownHours=1 did not enforce transfer block")
	}
}

func TestEmojifyFastPathAndMultiByteReplacement(t *testing.T) {
	m := map[string]string{"⚡": "12345", "🚀": "67890"}
	plain := "Привет, обычное сообщение без эмодзи!"
	if got := Emojify(plain, m); got != plain {
		t.Fatalf("plain text changed: %q", got)
	}
	in := "Старт ⚡ и <code>⚡</code> и 🚀"
	want := `Старт <tg-emoji emoji-id="12345">⚡</tg-emoji> и <code>⚡</code> и <tg-emoji emoji-id="67890">🚀</tg-emoji>`
	if got := Emojify(in, m); got != want {
		t.Fatalf("Emojify = %q, want %q", got, want)
	}
}

func TestDressAppliesIconsToEverySystemButtonIncludingCopyAndQR(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	client := tgate.NewClient("http://localhost", "tok", nil)
	out := tgate.NewOutbox(client, tgate.DefaultLimits, time.Now, func(int64) {}, func(error) {})
	be := &stubBackend{}
	var wg sync.WaitGroup
	bot := New(Deps{Backend: be, Client: client, Outbox: out, Go: wg.Go, Log: log, Now: time.Now})
	set := plus.NewStore(nil, log)
	bot.Plus(set, log)

	icons := map[string]plus.Icon{}
	for i, bt := range plus.Buttons {
		icons[bt.Key] = plus.Icon{ID: "524895545887350" + string(rune('1'+i%9)) + string(rune('0'+i/10)) + "01"}
	}
	cfg := plus.Default()
	cfg.Look.On = true
	cfg.Look.Icons = icons
	set.Use(cfg)

	w := wordsFor("ru")
	payload := map[string]any{
		"chat_id": 100,
		"text":    "connect",
		"reply_markup": map[string]any{
			"inline_keyboard": [][]map[string]any{
				{
					{"text": "Скопировать ссылку", "copy_text": map[string]any{"text": "https://sub.example/abc"}},
					{"text": "QR-код", "callback_data": "qr"},
				},
				{
					{"text": w.openPage, "web_app": map[string]any{"url": "https://app.example"}},
					{"text": w.back, "callback_data": "m"},
				},
				{
					{"text": w.support, "url": "https://t.me/support"},
					{"text": "Оплатить 199 ₽", "url": "https://pay.example/inv"},
				},
			},
		},
	}
	raw, _ := json.Marshal(payload)
	dressed, ok := bot.dress("sendMessage", raw)
	if !ok {
		t.Fatal("expected dress() to decorate buttons")
	}
	var outMsg struct {
		ReplyMarkup struct {
			InlineKeyboard [][]struct {
				Text string `json:"text"`
				Icon string `json:"icon_custom_emoji_id"`
			} `json:"inline_keyboard"`
		} `json:"reply_markup"`
	}
	if err := json.Unmarshal(dressed, &outMsg); err != nil {
		t.Fatal(err)
	}
	wantKeys := [][]string{
		{"copy", "qr"},
		{"app", "back"},
		{"support", "payurl"},
	}
	for r, row := range wantKeys {
		for c, key := range row {
			got := outMsg.ReplyMarkup.InlineKeyboard[r][c].Icon
			want := icons[key].ID
			if got != want {
				t.Fatalf("button [%d][%d] (%s) icon = %q, want %q", r, c, key, got, want)
			}
		}
	}
}

func TestSystemScreenPageAttachesMediaAndFallsBackWhenTooLong(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	client := tgate.NewClient("http://localhost", "tok", nil)
	out := tgate.NewOutbox(client, tgate.DefaultLimits, time.Now, func(int64) {}, func(error) {})
	var wg sync.WaitGroup
	bot := New(Deps{Backend: &stubBackend{}, Client: client, Outbox: out, Go: wg.Go, Log: log, Now: time.Now})
	set := plus.NewStore(nil, log)
	bot.Plus(set, log)

	cfg := plus.Default()
	cfg.ScreenMedia["sub"] = plus.Media{Kind: "photo", Source: "https://cdn.example/sub.png"}
	set.Use(cfg)

	shortPage := bot.screenPage("sub", "<b>Подписка</b>\nАктивна", nil)
	if shortPage.media == nil || shortPage.media.Source != "https://cdn.example/sub.png" {
		t.Fatalf("expected photo media attached to short system screen, got %+v", shortPage.media)
	}

	longText := make([]byte, plus.MaxPhotoText+50)
	for i := range longText {
		longText[i] = 'a'
	}
	longPage := bot.screenPage("sub", string(longText), nil)
	if longPage.media != nil {
		t.Fatalf("expected long system screen to fall back to plain text without media, got %+v", longPage.media)
	}
}

func TestSubsScreenTemplateAndCheckmarkPreserved(t *testing.T) {
	if got := StripLeadingEmoji("✓ admin"); got != "✓ admin" {
		t.Fatalf("StripLeadingEmoji stripped checkmark: got %q", got)
	}
	if got := StripLeadingEmoji("🔁 Мои подписки"); got != "Мои подписки" {
		t.Fatalf("StripLeadingEmoji did not strip leading emoji: got %q", got)
	}

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	client := tgate.NewClient("http://localhost", "tok", nil)
	out := tgate.NewOutbox(client, tgate.DefaultLimits, time.Now, func(int64) {}, func(error) {})
	var wg sync.WaitGroup
	bot := New(Deps{Backend: &stubBackend{}, Client: client, Outbox: out, Go: wg.Go, Log: log, Now: time.Now})
	set := plus.NewStore(nil, log)
	bot.Plus(set, log)

	cfg := plus.Default()
	cfg.Texts["subs.screen"] = "**{title}** ({count})\n\n{list}"
	cfg.Texts["subs.item"] = "{n}. {mark}**{name}**"
	cfg.ScreenMedia["subs"] = plus.Media{Kind: "photo", Source: "https://cdn.example/subs.png"}
	if err := cfg.Valid(); err != nil {
		t.Fatalf("subs config invalid: %v", err)
	}
	if err := CheckTexts(&cfg); err != nil {
		t.Fatalf("subs texts invalid: %v", err)
	}
	set.Use(cfg)

	w := wordsFor("ru")
	list := []db.User{{ID: 1, Name: "admin", Status: "active"}, {ID: 2, Name: "тестик", Status: "active"}}
	txt, ok := bot.subsScreenText(context.Background(), w, 100, list, list[0], time.Now())
	if !ok {
		t.Fatal("expected subsScreenText to render template")
	}
	if txt == "" || len(txt) < 10 {
		t.Fatalf("unexpected subsScreenText: %q", txt)
	}
	page := bot.screenPage("subs", txt, nil)
	if page.media == nil || page.media.Source != "https://cdn.example/subs.png" {
		t.Fatalf("expected subs screen media attached, got %+v", page.media)
	}

	// Checkmark must be on the right side of the selected subscription button.
	rows := subSwitchRows(list, 1, "su:", 2)
	if len(rows) != 1 || len(rows[0]) != 2 {
		t.Fatalf("expected 1 row of 2 buttons, got %+v", rows)
	}
	if rows[0][0].Text != "admin ✓" || rows[0][0].CallbackData != "su:1" {
		t.Fatalf("selected button = %+v, want Text='admin ✓' CallbackData='su:1'", rows[0][0])
	}
	if rows[0][1].Text != "тестик" || rows[0][1].CallbackData != "su:2" {
		t.Fatalf("other button = %+v, want Text='тестик' CallbackData='su:2'", rows[0][1])
	}
}

func TestReplaceMenuFallsBackToTextOnTelegramMediaError(t *testing.T) {
	var calls []string
	tgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method := strings.TrimPrefix(r.URL.Path, "/bottok/")
		calls = append(calls, method)
		w.Header().Set("Content-Type", "application/json")
		if method == "sendPhoto" {
			_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: wrong type of the web page content"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":42,"chat":{"id":100,"type":"private"}}}`))
	}))
	defer tgSrv.Close()

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	client := tgate.NewClient(tgSrv.URL, "tok", nil)
	out := tgate.NewOutbox(client, tgate.DefaultLimits, time.Now, func(int64) {}, func(error) {})
	var wg sync.WaitGroup
	bot := New(Deps{Backend: &stubBackend{}, Client: client, Outbox: out, Go: wg.Go, Log: log, Now: time.Now})
	set := plus.NewStore(nil, log)
	bot.Plus(set, log)

	cfg := plus.Default()
	cfg.Look.On = true
	cfg.Look.Icons["subitem"] = plus.Icon{ID: "5397940134840676193"}
	set.Use(cfg)

	page := menuPage{
		text:  "<b>Подписка «admin»</b>",
		media: &plus.Media{Kind: "photo", Source: "https://127.0.0.1/blocked.jpg"},
		kb:    &tgate.Keyboard{InlineKeyboard: [][]tgate.Button{{{Text: "admin ✓", CallbackData: "su:1"}}}},
	}
	if err := bot.replaceMenu(context.Background(), client, 100, page); err != nil {
		t.Fatalf("replaceMenu should fall back to text instead of failing: %v", err)
	}
	// sendPhoto must NOT be retried with stripped look; replaceMenu must immediately fall back to sendMessage.
	if len(calls) != 2 || calls[0] != "sendPhoto" || calls[1] != "sendMessage" {
		t.Fatalf("unexpected Telegram API calls: %v (want [sendPhoto sendMessage])", calls)
	}
	if ref, _ := bot.LastRefused(); ref != "" {
		t.Fatalf("media error must not set LastRefused, got %q", ref)
	}
	if med, at := bot.LastMediaError(); med == "" || at.IsZero() {
		t.Fatalf("expected LastMediaError to be recorded, got %q %v", med, at)
	}
	bot.ClearMediaError()
	if med, _ := bot.LastMediaError(); med != "" {
		t.Fatalf("ClearMediaError did not clear error: %q", med)
	}
}

func TestSingleVsMultiSubscriptionScreensAndButtons(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	client := tgate.NewClient("http://localhost", "tok", nil)
	out := tgate.NewOutbox(client, tgate.DefaultLimits, time.Now, func(int64) {}, func(error) {})
	var wg sync.WaitGroup
	bot := New(Deps{Backend: &stubBackend{}, Client: client, Outbox: out, Go: wg.Go, Log: log, Now: time.Now})
	set := plus.NewStore(nil, log)
	bot.Plus(set, log)

	// 1. Validate menu with TextMany, MediaMany, and Action.Subs filters.
	m := plus.Menu{
		On:   true,
		Main: "main",
		Screens: []plus.Screen{
			{
				ID:        "main",
				Name:      "Главное",
				Text:      "Одна подписка: {name} ({subs_count})",
				TextMany:  "Несколько подписок ({subs_count}): {name}",
				Media:     &plus.Media{Kind: "photo", Source: "https://cdn.example/one.jpg"},
				MediaMany: &plus.Media{Kind: "photo", Source: "https://cdn.example/many.jpg"},
				Rows: [][]plus.Action{
					{
						{Label: "Моя подписка", Do: "sub", Subs: "one"},
						{Label: "Мои подписки", Do: "sub", Subs: "many"},
					},
					{{Label: "Поддержка", Do: "url", URL: "https://t.me/help"}},
				},
			},
		},
	}
	m.Normalize()
	if err := m.Valid(); err != nil {
		t.Fatalf("menu should be valid: %v", err)
	}
	badMenu := m
	badMenu.Screens = []plus.Screen{{ID: "main", Rows: [][]plus.Action{{{Label: "X", Do: "sub", Subs: "invalid"}}}}}
	if err := badMenu.Valid(); err == nil {
		t.Fatal("expected invalid Action.Subs to fail validation")
	}

	// 2. drawTree splits text, media, {subs_count}, and buttons for 1 sub vs 2+ subs.
	cfg := Config{Lang: "ru"}
	w := wordsFor("ru")
	u1 := db.User{ID: 1, Name: "admin", Status: "active"}
	u2 := db.User{ID: 2, Name: "тестик", Status: "active"}

	pageOne, ok := bot.drawTree(context.Background(), cfg, w, 100, &m, m.Screens[0], "", "", subsOf{list: []db.User{u1}, u: u1, ok: true})
	if !ok {
		t.Fatal("drawTree(one) returned false")
	}
	if !strings.Contains(pageOne.text, "Одна подписка: admin (1)") {
		t.Fatalf("unexpected text for 1 sub: %q", pageOne.text)
	}
	if pageOne.media == nil || pageOne.media.Source != "https://cdn.example/one.jpg" {
		t.Fatalf("unexpected media for 1 sub: %+v", pageOne.media)
	}
	if pageOne.kb == nil || len(pageOne.kb.InlineKeyboard) != 2 || len(pageOne.kb.InlineKeyboard[0]) != 1 || pageOne.kb.InlineKeyboard[0][0].Text != "Моя подписка" {
		t.Fatalf("unexpected buttons for 1 sub: %+v", pageOne.kb)
	}

	pageMany, ok := bot.drawTree(context.Background(), cfg, w, 100, &m, m.Screens[0], "", "", subsOf{list: []db.User{u1, u2}, u: u1, ok: true})
	if !ok {
		t.Fatal("drawTree(many) returned false")
	}
	if !strings.Contains(pageMany.text, "Несколько подписок (2): admin") {
		t.Fatalf("unexpected text for 2+ subs: %q", pageMany.text)
	}
	if pageMany.media == nil || pageMany.media.Source != "https://cdn.example/many.jpg" {
		t.Fatalf("unexpected media for 2+ subs: %+v", pageMany.media)
	}
	if pageMany.kb == nil || len(pageMany.kb.InlineKeyboard) != 3 || len(pageMany.kb.InlineKeyboard[0]) != 1 || pageMany.kb.InlineKeyboard[0][0].Text != "Мои подписки" || pageMany.kb.InlineKeyboard[2][0].CallbackData != "w" {
		t.Fatalf("unexpected buttons for 2+ subs (subs_in_sub=false): %+v", pageMany.kb)
	}

	// 3. System screen "sub" splits sub.screen / sub.screen_many and screen_media["sub"] / ["sub_many"],
	// and subs_in_sub=true hides the automatic "w" row on Main menu.
	sCfg := plus.Default()
	sCfg.SubsInSub = true
	sCfg.Texts["sub.screen"] = "Один: {name}"
	sCfg.Texts["sub.screen_many"] = "Много ({subs_count}): {name}"
	sCfg.ScreenMedia["sub"] = plus.Media{Kind: "photo", Source: "https://cdn.example/sub1.jpg"}
	sCfg.ScreenMedia["sub_many"] = plus.Media{Kind: "photo", Source: "https://cdn.example/sub2.jpg"}
	if err := sCfg.Valid(); err != nil {
		t.Fatalf("settings valid failed: %v", err)
	}
	if err := CheckTexts(&sCfg); err != nil {
		t.Fatalf("CheckTexts failed: %v", err)
	}
	set.Use(sCfg)

	pageManyMerged, _ := bot.drawTree(context.Background(), cfg, w, 100, &m, m.Screens[0], "", "", subsOf{list: []db.User{u1, u2}, u: u1, ok: true})
	if pageManyMerged.kb == nil || len(pageManyMerged.kb.InlineKeyboard) != 2 || pageManyMerged.kb.InlineKeyboard[0][0].Text != "Мои подписки" {
		t.Fatalf("unexpected buttons for 2+ subs (subs_in_sub=true): %+v", pageManyMerged.kb)
	}

	// 4. Single button with LabelMany + {subs_count} changes label automatically without duplicating buttons.
	mSingle := plus.Menu{
		On:   true,
		Main: "main",
		Screens: []plus.Screen{{
			ID:   "main",
			Text: "Hi",
			Rows: [][]plus.Action{{{Label: "Моя подписка", LabelMany: "Мои подписки ({subs_count})", Do: "sub"}}},
		}},
	}
	if err := mSingle.Valid(); err != nil {
		t.Fatalf("mSingle valid failed: %v", err)
	}
	p1, _ := bot.drawTree(context.Background(), cfg, w, 100, &mSingle, mSingle.Screens[0], "", "", subsOf{list: []db.User{u1}, u: u1, ok: true})
	if p1.kb == nil || p1.kb.InlineKeyboard[0][0].Text != "Моя подписка" {
		t.Fatalf("1 sub label = %+v, want 'Моя подписка'", p1.kb)
	}
	p2, _ := bot.drawTree(context.Background(), cfg, w, 100, &mSingle, mSingle.Screens[0], "", "", subsOf{list: []db.User{u1, u2}, u: u1, ok: true})
	if p2.kb == nil || p2.kb.InlineKeyboard[0][0].Text != "Мои подписки (2)" {
		t.Fatalf("2+ subs label = %+v, want 'Мои подписки (2)'", p2.kb)
	}

	varsOne := map[string]string{"name": "admin", "subs_count": "1"}
	txt1, ok := bot.subScreenText(context.Background(), w, 1, varsOne, "", false)
	if !ok || txt1 != "Один: admin" {
		t.Fatalf("subScreenText(one) = %q (%v)", txt1, ok)
	}
	varsMany := map[string]string{"name": "admin", "subs_count": "3"}
	txt2, ok := bot.subScreenText(context.Background(), w, 1, varsMany, "", true)
	if !ok || txt2 != "Много (3): admin" {
		t.Fatalf("subScreenText(many) = %q (%v)", txt2, ok)
	}
	if med := bot.screenMedia("sub_many"); med == nil || med.Source != "https://cdn.example/sub2.jpg" {
		t.Fatalf("screenMedia(sub_many) = %+v", med)
	}
}

func TestPoolsInCustomMenuAndExtraDevicePurchase(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	client := tgate.NewClient("http://localhost", "tok", nil)
	out := tgate.NewOutbox(client, tgate.DefaultLimits, time.Now, func(int64) {}, func(error) {})
	be := &stubBackend{
		pools: []Pool{
			{Name: "Белые списки 🚀", Used: 1 * domain.GiB, Limit: 5 * domain.GiB},
			{Name: "VIP *special*", Used: 2 * domain.GiB, Limit: 10 * domain.GiB},
		},
		shop: stubShop{
			hasDevice: true,
			deviceOffer: billing.DeviceOffer{
				Limit: 3, Extra: 1, Max: 5, Rub: 9900, Stars: 60, Keep: true,
			},
			deviceAvail: billing.Available{Stars: true, Addons: []string{"yookassa"}},
			devicePayment: db.Payment{
				TariffName: "+1 устройство", Amount: 9900, Currency: "RUB", PayUrl: "https://pay.example/dev",
			},
		},
	}
	var wg sync.WaitGroup
	bot := New(Deps{Backend: be, Client: client, Outbox: out, Go: wg.Go, Log: log, Now: time.Now})
	set := plus.NewStore(nil, log)
	bot.Plus(set, log)

	// 1. Custom screen with {pools} repeats prefix for multiple pools & escapes Markdown in pool names.
	m := plus.Menu{
		On:   true,
		Main: "main",
		Screens: []plus.Screen{{
			ID:   "main",
			Text: "**{brand}**\n├ 📦 {pools}\n└ 📲 {devices}",
			Rows: [][]plus.Action{{{Label: "Докупить устройство", Do: "buy_device"}}},
		}},
	}
	if err := m.Valid(); err != nil {
		t.Fatalf("menu valid failed: %v", err)
	}
	cfg := Config{Lang: "ru"}
	w := wordsFor("ru")
	u := db.User{ID: 1, Name: "admin", Status: "active"}

	page, ok := bot.drawTree(context.Background(), cfg, w, 100, &m, m.Screens[0], "", "", subsOf{list: []db.User{u}, u: u, ok: true})
	if !ok {
		t.Fatal("drawTree returned false")
	}
	if !strings.Contains(page.text, "├ 📦 Белые списки 🚀:") || !strings.Contains(page.text, "├ 📦 VIP *special*:") {
		t.Fatalf("pools not rendered or not escaped properly: %q", page.text)
	}
	if page.kb == nil || len(page.kb.InlineKeyboard) != 1 || page.kb.InlineKeyboard[0][0].CallbackData != "e" {
		t.Fatalf("expected buy_device button 'e', got %+v", page.kb)
	}

	// 2. When user has no separate-limit pools, the {pools} line drops cleanly.
	be.pools = nil
	pageNoPools, _ := bot.drawTree(context.Background(), cfg, w, 100, &m, m.Screens[0], "", "", subsOf{list: []db.User{u}, u: u, ok: true})
	if strings.Contains(pageNoPools.text, "📦") || strings.Contains(pageNoPools.text, "{pools}") {
		t.Fatalf("empty pools line was not dropped: %q", pageNoPools.text)
	}

	// 3. Extra device screen ("e" and "e:d") + custom template + invoice ("ep:y").
	sCfg := plus.Default()
	sCfg.Texts["device.screen"] = "**{title}**\n{now}\n{term}\n{left}\n\n{question}"
	sCfg.ScreenMedia["device"] = plus.Media{Kind: "photo", Source: "https://cdn.example/dev.jpg"}
	if err := sCfg.Valid(); err != nil {
		t.Fatalf("device settings valid failed: %v", err)
	}
	if err := CheckTexts(&sCfg); err != nil {
		t.Fatalf("device CheckTexts failed: %v", err)
	}
	set.Use(sCfg)

	txt, kb := bot.extraDevice(context.Background(), w, 100, u, "e", "d", "")
	if !strings.Contains(txt, "Сейчас устройств: 3, станет 4.") || !strings.Contains(txt, "Можно докупить ещё: 4.") {
		t.Fatalf("unexpected extraDevice text: %q", txt)
	}
	if kb == nil || len(kb.InlineKeyboard) != 3 || kb.InlineKeyboard[2][0].CallbackData != "d" {
		t.Fatalf("expected 2 payment rows + back to 'd', got %+v", kb)
	}

	invText, invKB := bot.extraDevice(context.Background(), w, 100, u, "ep", "y", "")
	if !strings.Contains(invText, "99 ₽") || invKB == nil || invKB.InlineKeyboard[0][0].URL != "https://pay.example/dev" {
		t.Fatalf("unexpected deviceInvoice: %q %+v", invText, invKB)
	}
}

func TestAuditRegressions(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	client := tgate.NewClient("http://127.0.0.1:1", "tok", nil)
	out := tgate.NewOutbox(client, tgate.DefaultLimits, time.Now, func(int64) {}, func(error) {})
	be := &stubBackend{}
	var wg sync.WaitGroup
	bot := New(Deps{Backend: be, Client: client, Outbox: out, Go: wg.Go, Log: log, Now: time.Now})
	set := plus.NewStore(nil, log)
	bot.Plus(set, log)

	// 1. subsScreenText must keep both current and non-current subscriptions (empty {mark} must not drop line).
	sCfg := plus.Default()
	sCfg.Texts["subs.screen"] = "**Мои подписки**\n{list}"
	sCfg.Texts["subs.item"] = "{mark}**{name}** — {state}"
	set.Use(sCfg)
	w := wordsFor("ru")
	u1 := db.User{ID: 1, Name: "Основная", Status: "active"}
	u2 := db.User{ID: 2, Name: "тестик", Status: "active"}
	gotSubs, ok := bot.subsScreenText(context.Background(), w, 100, []db.User{u1, u2}, u1, time.Now())
	if !ok || !strings.Contains(gotSubs, "Основная") || !strings.Contains(gotSubs, "тестик") {
		t.Fatalf("subsScreenText dropped non-current subscription: ok=%v text=%q", ok, gotSubs)
	}

	// 2. treeFor must enforce menu.Active() and screen reachability (status/tariff/subs gating).
	menu := plus.NewMenu(nil, log)
	bot.PlusExtras(Extras{Menu: menu})
	mOff := plus.Menu{
		On:   false,
		Main: "root",
		Screens: []plus.Screen{
			{ID: "root", Text: "Root", Rows: [][]plus.Action{{{Label: "VIP", Do: "screen", To: "vip", Tariffs: []string{"Pro"}}}}},
			{ID: "vip", Text: "Secret VIP Promo"},
		},
	}
	menu.Use(mOff)
	cfg := Config{Lang: "ru"}
	if _, ok := bot.treeFor(context.Background(), cfg, w, 100, treeCode, "vip", "", subsOf{list: []db.User{u1}, u: u1, ok: true}); ok {
		t.Fatal("treeFor must reject k:<id> when Menu.On is false")
	}
	mOn := mOff
	mOn.On = true
	menu.Use(mOn)
	// User without Pro tariff cannot bypass button filter by sending raw callback k:vip (falls back to Root).
	if page, ok := bot.treeFor(context.Background(), cfg, w, 100, treeCode, "vip", "", subsOf{list: []db.User{u1}, u: u1, ok: true}); !ok || strings.Contains(page.text, "Secret VIP Promo") || !strings.Contains(page.text, "Root") {
		t.Fatalf("treeFor must block direct k:vip navigation for user without Pro tariff, ok=%v text=%q", ok, page.text)
	}
	// User with Pro tariff can open vip.
	uPro := db.User{ID: 3, Name: "ProSub", Status: "active", TariffID: sql.NullInt64{Int64: 7, Valid: true}}
	bePro := &tariffBackend{stubBackend: stubBackend{}, tariffName: "Pro"}
	botPro := New(Deps{Backend: bePro, Client: client, Outbox: out, Go: wg.Go, Log: log, Now: time.Now})
	botPro.Plus(set, log)
	botPro.PlusExtras(Extras{Menu: menu})
	if page, ok := botPro.treeFor(context.Background(), cfg, w, 100, treeCode, "vip", "", subsOf{list: []db.User{uPro}, u: uPro, ok: true}); !ok || !strings.Contains(page.text, "Secret VIP Promo") {
		t.Fatalf("expected Pro user to reach vip screen, ok=%v text=%q", ok, page.text)
	}

	// 3. CheckTexts rejects stray '%' / '%100' and accepts '%%'.
	bad1 := plus.Default()
	bad1.Texts["payButton"] = "Оплатить %s со скидкой 50%"
	if err := CheckTexts(&bad1); err == nil {
		t.Fatal("CheckTexts should reject stray '%' in format string")
	}
	bad2 := plus.Default()
	bad2.Texts["payButton"] = "Оплатить %s на %100"
	if err := CheckTexts(&bad2); err == nil {
		t.Fatal("CheckTexts should reject '%100'")
	}
	good := plus.Default()
	good.Texts["payButton"] = "Оплатить %s со скидкой 50%%"
	if err := CheckTexts(&good); err != nil {
		t.Fatalf("CheckTexts should accept escaped '%%%%': %v", err)
	}

	// 4. Emojify must not split ZWJ / skin-tone / keycap sequences.
	seqMap := map[string]string{"👍": "111", "1": "222", "👨": "333"}
	seqIn := "👍🏽 1️⃣ 👨‍👩‍👧 👍"
	seqGot := Emojify(seqIn, seqMap)
	if !strings.HasPrefix(seqGot, "👍🏽 1️⃣ 👨‍👩‍👧 ") || !strings.HasSuffix(seqGot, `<tg-emoji emoji-id="111">👍</tg-emoji>`) {
		t.Fatalf("Emojify split composite emoji sequence: %q", seqGot)
	}

	// 5. devices() paginates cleanly when > 10 devices exist.
	devBe := &manyDevicesBackend{count: 15}
	devBot := New(Deps{Backend: devBe, Client: client, Outbox: out, Go: wg.Go, Log: log, Now: time.Now})
	page0Text, page0KB := devBot.devices(context.Background(), w, u1, "d", 0, "", time.Now())
	if !strings.Contains(page0Text, "Device 1") || strings.Contains(page0Text, "Device 11") {
		t.Fatalf("page 0 devices unexpected: %q", page0Text)
	}
	hasNext := false
	for _, row := range page0KB.InlineKeyboard {
		for _, btn := range row {
			if btn.CallbackData == "dp:1" {
				hasNext = true
			}
		}
	}
	if !hasNext {
		t.Fatalf("expected pagination button dp:1 on page 0, got %+v", page0KB.InlineKeyboard)
	}
	page1Text, page1KB := devBot.devices(context.Background(), w, u1, "dp", 1, "", time.Now())
	if !strings.Contains(page1Text, "Device 15") || strings.Contains(page1Text, "Device 1\n") {
		t.Fatalf("page 1 devices unexpected: %q", page1Text)
	}
	hasPrev := false
	for _, row := range page1KB.InlineKeyboard {
		for _, btn := range row {
			if btn.CallbackData == "dp:0" {
				hasPrev = true
			}
		}
	}
	if !hasPrev {
		t.Fatalf("expected pagination button dp:0 on page 1, got %+v", page1KB.InlineKeyboard)
	}
}

func TestAskOwnerDoubleTapReturnsAskedAndOnPressRunsOnceOnRetry(t *testing.T) {
	var editHits atomic.Int32
	tgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/bottok/editMessageText" {
			if editHits.Add(1) == 1 {
				w.WriteHeader(http.StatusBadGateway)
				_, _ = w.Write([]byte(`{"ok":false,"error_code":502,"description":"Bad Gateway"}`))
				return
			}
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":10}}`))
	}))
	defer tgSrv.Close()

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	client := tgate.NewClient(tgSrv.URL, "tok", nil)
	lim := tgate.Limits{Total: 100, Bulk: 20, PerChat: 10, Burst: 10, Workers: 1, MaxTries: 3}
	out := tgate.NewOutbox(client, lim, time.Now, func(int64) {}, func(error) {})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go out.Run(ctx)

	var reissueCalls atomic.Int32
	be := &reissueCountBackend{calls: &reissueCalls}
	g := guard.New(guard.Config{Enabled: true, MsgRate: 100, MsgBurst: 50, TransferCooldownHours: 2}, time.Now)
	var wg sync.WaitGroup
	bot := New(Deps{Backend: be, Client: client, Outbox: out, Go: wg.Go, Log: log, Now: time.Now, Guard: g})

	// 1. Double-tap askOwner returns transferAsked (not transferDeniedNew).
	w := wordsFor("ru")
	u := db.User{ID: 77, Name: "Sub"}
	first := bot.askOwner(ctx, w, 500, "Alice", u, 501)
	second := bot.askOwner(ctx, w, 500, "Alice", u, 501)
	if first != w.transferAsked || second != w.transferAsked {
		t.Fatalf("askOwner double-tap = (%q, %q), want both %q", first, second, w.transferAsked)
	}

	// 2. onPress builds screen once before Outbox, so 502 retry does not re-execute Reissue.
	bot.onPress(ctx, &tgate.CallbackQuery{
		ID:      "cb1",
		From:    tgate.User{ID: 500, FirstName: "Alice"},
		Message: &tgate.Message{MessageID: 10, Text: "menu", Chat: tgate.Chat{ID: 500, Type: "private"}},
		Data:    "rn:1",
	})
	deadline := time.Now().Add(3 * time.Second)
	for editHits.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}
	if editHits.Load() < 2 {
		t.Fatalf("expected Outbox retry on 502, editHits=%d", editHits.Load())
	}
	if got := reissueCalls.Load(); got != 1 {
		t.Fatalf("Reissue called %d times across Outbox retry, want 1", got)
	}
	wg.Wait()
}

type tariffBackend struct {
	stubBackend
	tariffName string
}

func (b *tariffBackend) Tariff(context.Context, int64) (db.Tariff, error) {
	return db.Tariff{ID: 7, Name: b.tariffName}, nil
}

type manyDevicesBackend struct {
	stubBackend
	count int
}

func (b *manyDevicesBackend) DeviceBinding(context.Context) bool { return true }
func (b *manyDevicesBackend) Devices(context.Context, int64) ([]db.BoundDevice, error) {
	out := make([]db.BoundDevice, 0, b.count)
	for i := 1; i <= b.count; i++ {
		lbl := "Device " + string(rune('0'+i/10)) + string(rune('0'+i%10))
		if i < 10 {
			lbl = "Device " + string(rune('0'+i))
		}
		out = append(out, db.BoundDevice{ID: int64(i), Name: lbl})
	}
	return out, nil
}
func (b *manyDevicesBackend) UnbindState(context.Context, int64) (domain.UnbindState, error) {
	return domain.UnbindState{}, nil
}

type reissueCountBackend struct {
	stubBackend
	calls *atomic.Int32
}

func (b *reissueCountBackend) Context(context.Context, int64) (Account, error) {
	u := db.User{ID: 1, Name: "Main", Status: "active"}
	return Account{Chat: db.TgChat{TgID: 500, Current: u.ID}, HasChat: true, Links: []db.User{u}}, nil
}
func (b *reissueCountBackend) Reissue(context.Context, int64) error {
	b.calls.Add(1)
	return nil
}

func TestBuyDeviceFlexibleLookProviderIconsVisibilityAndCustomEmojiMarkdown(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	client := tgate.NewClient("http://127.0.0.1:1", "tok", nil)
	out := tgate.NewOutbox(client, tgate.DefaultLimits, time.Now, func(int64) {}, func(error) {})
	be := &stubBackend{}
	be.shop.hasDevice = true
	be.shop.deviceOffer = billing.DeviceOffer{Limit: 3, Extra: 0, Max: 5, Rub: 9900, Stars: 60}
	be.shop.deviceAvail = billing.Available{Addons: []string{"yookassa", "cryptobot"}}
	var wg sync.WaitGroup
	bot := New(Deps{Backend: be, Client: client, Outbox: out, Go: wg.Go, Log: log, Now: time.Now})
	set := plus.NewStore(nil, log)
	bot.Plus(set, log)

	cfg := plus.Default()
	cfg.Look.On = true
	cfg.Look.StripEmoji = true
	cfg.Look.Icons = map[string]plus.Icon{
		"buy_device": {ID: "5249999999999999901", Style: "success"},
		"pay":        {ID: "5249999999999999902", Style: "primary"},
		"pay_card":   {ID: "5249999999999999903", Style: "success"},
		"pay_stars":  {ID: "5249999999999999904"},
	}
	cfg.Texts["buyDevice"] = "📱 +1 устройство"
	if err := cfg.Valid(); err != nil {
		t.Fatalf("settings valid failed: %v", err)
	}
	if err := CheckTexts(&cfg); err != nil {
		t.Fatalf("CheckTexts failed: %v", err)
	}
	set.Use(cfg)

	// 1. dress() styles both e (Sub) and e:d (Devices) with buy_device icon+style and strips leading emoji,
	// and styles ep:<uid>:<prov>[:d] with per-provider keys (falling back to pay for style/missing icon).
	payload := map[string]any{
		"chat_id": 100,
		"text":    "test",
		"reply_markup": map[string]any{
			"inline_keyboard": [][]map[string]any{
				{{"text": "📱 +1 устройство", "callback_data": "e"}},
				{{"text": "📱 +1 устройство", "callback_data": "e:d"}},
				{{"text": "💳 Картой — 99 ₽", "callback_data": "ep:42:y:d"}},
				{{"text": "⭐ Stars — ⭐ 60", "callback_data": "ep:42:s"}},
				{{"text": "💎 Криптой — 99 ₽", "callback_data": "ep:42:c"}},
			},
		},
	}
	raw, _ := json.Marshal(payload)
	dressed, ok := bot.dress("sendMessage", raw)
	if !ok {
		t.Fatal("expected dress() to decorate buy_device and payment buttons")
	}
	var outMsg struct {
		ReplyMarkup struct {
			InlineKeyboard [][]struct {
				Text  string `json:"text"`
				Icon  string `json:"icon_custom_emoji_id"`
				Style string `json:"style"`
			} `json:"inline_keyboard"`
		} `json:"reply_markup"`
	}
	if err := json.Unmarshal(dressed, &outMsg); err != nil {
		t.Fatal(err)
	}
	kb := outMsg.ReplyMarkup.InlineKeyboard
	if kb[0][0].Icon != "5249999999999999901" || kb[0][0].Style != "success" || kb[0][0].Text != "+1 устройство" {
		t.Fatalf("buy_device 'e' = %+v", kb[0][0])
	}
	if kb[1][0].Icon != "5249999999999999901" || kb[1][0].Style != "success" || kb[1][0].Text != "+1 устройство" {
		t.Fatalf("buy_device 'e:d' = %+v", kb[1][0])
	}
	if kb[2][0].Icon != "5249999999999999903" || kb[2][0].Style != "success" {
		t.Fatalf("pay_card 'ep:42:y:d' = %+v", kb[2][0])
	}
	// pay_stars sets its own icon and inherits style "primary" from fallback "pay".
	if kb[3][0].Icon != "5249999999999999904" || kb[3][0].Style != "primary" {
		t.Fatalf("pay_stars 'ep:42:s' = %+v", kb[3][0])
	}
	// pay_crypto not configured -> falls back cleanly to "pay" icon+style.
	if kb[4][0].Icon != "5249999999999999902" || kb[4][0].Style != "primary" {
		t.Fatalf("pay_crypto fallback 'ep:42:c' = %+v", kb[4][0])
	}

	// 2. Custom menu buy_device button strips leading emoji when own Icon + StripEmoji are set.
	w := wordsFor("ru")
	u := db.User{ID: 42, Name: "Main", Status: "active"}
	btn, ok := bot.actionButton(context.Background(), Config{Lang: "ru"}, w, 100,
		plus.Action{Label: "📱 Докупить слот", Do: "buy_device", Icon: "5249999999999999909", Style: "danger"},
		"main", false, "", subsOf{list: []db.User{u}, u: u, ok: true})
	if !ok || btn.Text != "Докупить слот" || btn.Icon != "5249999999999999909" || btn.Style != "danger" {
		t.Fatalf("custom buy_device actionButton = %+v, ok=%v", btn, ok)
	}

	// 3. HideBuyDeviceSub / HideBuyDeviceDevs hide auto button on Sub / Devices screens.
	cfg.HideBuyDeviceSub = true
	cfg.HideBuyDeviceDevs = true
	set.Use(cfg)
	devBe := &manyDevicesBackend{count: 1}
	devBe.shop = be.shop
	devBot := New(Deps{Backend: devBe, Client: client, Outbox: out, Go: wg.Go, Log: log, Now: time.Now})
	devBot.Plus(set, log)
	_, devKB := devBot.devices(context.Background(), w, u, "d", 0, "", time.Now())
	for _, row := range devKB.InlineKeyboard {
		for _, b := range row {
			if b.CallbackData == "e:d" || b.CallbackData == "e" {
				t.Fatalf("expected buy_device button to be hidden on Devices when HideBuyDeviceDevs=true")
			}
		}
	}

	// 4. Inline Telegram Premium emoji syntax [📱](tg://emoji?id=...) renders to <tg-emoji>.
	rendered := render("Нажми [📱](tg://emoji?id=5399978620808638859) для докупки", nil)
	want := `Нажми <tg-emoji emoji-id="5399978620808638859">📱</tg-emoji> для докупки`
	if rendered != want {
		t.Fatalf("render tg://emoji = %q, want %q", rendered, want)
	}

	// 5. Granular pool variables ({pool_traffic}, {pool_name}, {pool_used}, {pool_limit}, {pool_left}).
	const giB = int64(1 << 30)
	poolBe := &stubBackend{
		pools: []Pool{
			{Name: "Белые списки 🚀", Used: 2 * giB, Limit: 5 * giB},
		},
	}
	poolBot := New(Deps{Backend: poolBe, Client: client, Outbox: out, Go: wg.Go, Log: log, Now: time.Now})
	poolBot.Plus(set, log)
	mPool := plus.Menu{
		On:   true,
		Main: "main",
		Screens: []plus.Screen{{
			ID:   "main",
			Text: "├ 🔦 **Обход БС:** *{pool_traffic}*\n├ 📊 {pool_used} / {pool_limit} (осталось {pool_left})\n└ 💻 {devices}",
		}},
	}
	p1, ok := poolBot.drawTree(context.Background(), Config{Lang: "ru"}, w, 100, &mPool, mPool.Screens[0], "", "", subsOf{list: []db.User{u}, u: u, ok: true})
	if !ok {
		t.Fatal("drawTree with pool_traffic returned false")
	}
	if strings.Contains(p1.text, "Белые списки") {
		t.Fatalf("pool_traffic must not include group name: %q", p1.text)
	}
	if !strings.Contains(p1.text, "<i>2 ГБ из 5 ГБ</i>") || !strings.Contains(p1.text, "2 ГБ / 5 ГБ (осталось 3 ГБ)") {
		t.Fatalf("unexpected granular pool rendering: %q", p1.text)
	}

	// Multiple pools repeat a combined {pool_name} + {pool_traffic} line cleanly and escape Markdown.
	poolBe.pools = []Pool{
		{Name: "БС *one*", Used: giB, Limit: 5 * giB},
		{Name: "VIP", Used: 5 * giB, Limit: 5 * giB, Exhausted: true},
	}
	mMulti := plus.Menu{
		On:   true,
		Main: "main",
		Screens: []plus.Screen{{
			ID:   "main",
			Text: "├ 📦 **{pool_name}:** *{pool_traffic}*",
		}},
	}
	p2, _ := poolBot.drawTree(context.Background(), Config{Lang: "ru"}, w, 100, &mMulti, mMulti.Screens[0], "", "", subsOf{list: []db.User{u}, u: u, ok: true})
	if !strings.Contains(p2.text, "<b>БС *one*:</b> <i>1 ГБ из 5 ГБ</i>") || !strings.Contains(p2.text, "<b>VIP:</b> <i>5 ГБ из 5 ГБ — закончился до сброса</i>") {
		t.Fatalf("unexpected multi-pool rendering: %q", p2.text)
	}

	// Zero pools drop lines containing {pool_traffic} cleanly.
	poolBe.pools = nil
	p0, _ := poolBot.drawTree(context.Background(), Config{Lang: "ru"}, w, 100, &mPool, mPool.Screens[0], "", "", subsOf{list: []db.User{u}, u: u, ok: true})
	if strings.Contains(p0.text, "Обход БС") || strings.Contains(p0.text, "pool_") {
		t.Fatalf("empty pool lines were not dropped: %q", p0.text)
	}

	// 6. payButtons puts Card/SBP (yookassa) first, Telegram Stars second (with crisp ★), CryptoBot last.
	payRows := w.payButtons("py:1:", 125, 14900, billing.Available{Stars: true, Addons: []string{"cryptobot", "yookassa"}}, func(id string) string { return id })
	if len(payRows) != 3 {
		t.Fatalf("expected 3 pay rows, got %d", len(payRows))
	}
	if payRows[0][0].CallbackData != "py:1:y" || payRows[1][0].CallbackData != "py:1:s" || payRows[2][0].CallbackData != "py:1:c" {
		t.Fatalf("unexpected pay button order: %+v", payRows)
	}
	if strings.Contains(payRows[1][0].Text, "⭐ 125") || !strings.Contains(payRows[1][0].Text, "125 ★") {
		t.Fatalf("unexpected Stars button text: %q", payRows[1][0].Text)
	}
}
