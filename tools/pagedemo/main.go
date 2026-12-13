// pagedemo runs the 5-tab settings UI locally inside a Mikan iframe harness on
// http://127.0.0.1:28480/ with realistic mock data for visual testing.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"slices"
	"sync"
	"time"

	"mikanbot/internal/addon"
	"mikanbot/internal/events"
	"mikanbot/internal/guard"
	"mikanbot/internal/integration"
	"mikanbot/internal/plus"
	"mikanbot/internal/plus/plustest"
	"mikanbot/internal/tgbot"
)

const harnessHTML = `<!doctype html>
<html lang="ru">
<head>
<meta charset="utf-8">
<title>Mikan Admin — Demo Harness (mikan-tg-bot)</title>
<style>
  :root { color-scheme: light dark; }
  body { margin: 0; font-family: system-ui, sans-serif; background: radial-gradient(circle at 20% 0%, #1d1636 0%, #07060f 65%); color: #f1effa; min-height: 100vh; }
  @media (prefers-color-scheme: light) { body { background: radial-gradient(circle at 20% 0%, #eef2f9 0%, #e4e8f0 70%); color: #161a24; } }
  .bar { padding: 10px 20px; border-bottom: 1px solid rgba(255,255,255,0.08); display: flex; justify-content: space-between; align-items: center; font-size: 13px; color: #9792b6; }
  iframe { width: 100%; height: calc(100vh - 42px); border: 0; display: block; background: transparent; }
</style>
</head>
<body>
<div class="bar">
  <b>Mikan Panel · Демо-стенд аддона mikan-tg-bot</b>
  <span>Режим песочницы sandbox="allow-scripts"</span>
</div>
<iframe id="frame" sandbox="allow-scripts" src="/ui/index.html"></iframe>
<script>
window.addEventListener("message", async (ev) => {
  const frame = document.getElementById("frame");
  if (!frame || ev.source !== frame.contentWindow) return;
  const m = ev.data;
  if (!m || m.type !== "rpc") return;
  try {
    const res = await fetch("/v2/ui/rpc", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ method: m.method, path: m.path, body: m.body }),
    });
    const body = await res.json().catch(() => null);
    ev.source.postMessage({ type: "rpc-result", id: m.id, status: res.status, body }, "*");
  } catch (e) {
    ev.source.postMessage({ type: "rpc-result", id: m.id, status: 502, body: { code: "network", message: e.message } }, "*");
  }
});
</script>
</body>
</html>`

func main() {
	listen := flag.String("listen", "127.0.0.1:28480", "listen address")
	fresh := flag.Bool("fresh", false, "start with empty KV and unconfigured SDK/webhooks/holder")
	flag.Parse()

	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	kv, kvSrv := plustest.NewKV("p")
	defer kvSrv.Close()

	mux := http.NewServeMux()
	mux.Handle("/panel/v2/kv", kv)
	mux.Handle("/panel/v2/kv/", kv)
	mux.HandleFunc("/panel/v2/users", func(w http.ResponseWriter, _ *http.Request) {
		var subs []plus.Sub
		tariffs := []string{"Пробный", "Standard", "Pro", "Family"}
		for i := int64(1); i <= 48; i++ {
			tg := 1000 + i
			state := "active"
			if i%4 == 0 {
				state = "expired"
			}
			exp := time.Now().Add(time.Duration(i) * 24 * time.Hour)
			subs = append(subs, plus.Sub{ID: i, Name: fmt.Sprintf("sub-%d", i), State: state, TariffName: tariffs[i%int64(len(tariffs))], ExpiresAt: &exp, TgID: &tg})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"users": subs, "next": nil})
	})
	panelSrv := httptest.NewServer(mux)
	defer panelSrv.Close()
	base := panelSrv.URL + "/panel/v2"

	kvc := plus.NewKV(base, "p", nil)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	set := plus.NewStore(kvc, log)
	set.Check(tgbot.CheckTexts)
	menu := plus.NewMenu(kvc, log)
	auto := plus.NewAuto(kvc, log, time.Now)
	chats := plus.NewChats(kvc, log, time.Now)
	stats := plus.NewStats(kvc, log, time.Now)
	if *fresh {
		_ = set.Load(ctx)
		_ = menu.Load(ctx)
		_ = auto.Load(ctx)
		_ = chats.Load(ctx)
		_ = stats.Load(ctx)
	} else {
		demoSettings := plus.Default()
		demoSettings.Look.On = true
		demoSettings.Look.Library = []plus.EmojiItem{
			{ID: "5400060968216599913", Name: "Подписка", Char: "💎"},
			{ID: "5397694634510037843", Name: "Подключить", Char: "⚡️"},
			{ID: "5397899349831234266", Name: "Оплата", Char: "💳"},
			{ID: "5399978620808638859", Name: "Устройства", Char: "📱"},
			{ID: "5397874997366667679", Name: "Поддержка", Char: "🎧"},
			{ID: "5247177329528056579", Name: "QR-код", Char: "📷"},
		}
		demoSettings.TestChat = 123456789
		_, _ = set.Save(ctx, demoSettings)
		_, _ = menu.Save(ctx, plus.StarterMenu(), func(m *plus.Menu, t int64) { m.Saved = t })
		_ = auto.Load(ctx)
		_ = chats.Load(ctx)
		for i := int64(1); i <= 75; i++ {
			chats.Seen(1000+i, fmt.Sprintf("Пользователь %d", i), true)
		}
		chats.Blocked(1075)
		_ = stats.Load(ctx)
		for i := int64(1); i <= 25; i++ {
			stats.Sent("m.paid_new")
			if i%3 == 0 {
				stats.Pressed("m.paid_new", 1000+i)
				stats.Pressed("m.paid_new", 1000+i)
			}
		}
	}

	users := plus.NewUsers(base, "p", log)
	if !*fresh {
		_ = users.Refresh(ctx)
	}
	jobs := plus.NewBroadcasts(kvc)

	diag := &demoDiag{
		dlq: []integration.DeadEvent{
			{Key: "00000000000000000105", Event: events.Event{ID: 105, Type: "node.down"}, Attempts: 8, LastErr: "telegram 502: bad gateway", FailedAt: time.Now().Add(-12 * time.Minute).Unix()},
		},
		recent: []integration.LogEntry{
			{ID: 106, Type: "payment.paid", Status: "delivered", At: time.Now().Add(-2 * time.Minute).Unix(), Attempts: 1},
			{ID: 105, Type: "node.down", Status: "dlq", At: time.Now().Add(-12 * time.Minute).Unix(), Attempts: 8, Error: "telegram 502: bad gateway"},
			{ID: 104, Type: "webhook.test", Status: "test", At: time.Now().Add(-30 * time.Minute).Unix()},
		},
	}

	const tok = "demotoken"
	addonHandler := addon.Handler(addon.Deps{
		ID:          "mikan-tg-bot",
		Token:       tok,
		Version:     "1.0.0-demo",
		WebhookURL:  "http://127.0.0.1:18495/webhooks/mikan",
		Set:         set,
		Log:         log,
		Texts:       tgbot.TextEntries,
		Menu:        menu,
		Auto:        auto,
		Chats:       chats,
		Users:       users,
		Jobs:        jobs,
		Vars:        tgbot.Vars,
		Stats:       stats,
		WebhookDiag: diag,
		GuardMetrics: func() guard.Metrics {
			return guard.Metrics{DroppedNonPrivate: 3, RateLimited: 14, LinkThrottled: 2, FreshThrottled: 4}
		},
		BuiltinDefaults: func(context.Context) map[string]string {
			out := map[string]string{}
			for _, m := range plus.Builtins {
				out[m.Key] = "Стандартное сообщение mikan для «" + m.Name + "»."
			}
			return out
		},
		PanelNotify: func(context.Context) map[string]bool {
			return map[string]bool{"expire_3d": true, "expire_1d": true, "expired": false, "traffic_90": true, "traffic_100": true}
		},
		Bot: &demoBot{ctx: ctx, jobs: jobs, chats: chats, users: users, log: log, holder: !*fresh},
	})

	outer := http.NewServeMux()
	outer.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, harnessHTML)
			return
		}
		// Inject demo token so the local harness works directly in any browser.
		r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
			return
		}
		req := r.Clone(r.Context())
		req.Body = io.NopCloser(bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tok)
		addonHandler.ServeHTTP(w, req)
	})

	srv := &http.Server{
		Addr:              *listen,
		Handler:           outer,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()
	log.Info("pagedemo ready", "url", "http://"+*listen+"/")
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Error("pagedemo failed", "err", err)
	}
}

type demoDiag struct {
	mu     sync.Mutex
	dlq    []integration.DeadEvent
	recent []integration.LogEntry
}

func (d *demoDiag) Diagnostics(context.Context) integration.DiagnosticsView {
	d.mu.Lock()
	defer d.mu.Unlock()
	return integration.DiagnosticsView{
		QueueCount:     0,
		DLQ:            slices.Clone(d.dlq),
		Recent:         slices.Clone(d.recent),
		LastReceivedAt: time.Now().Add(-2 * time.Minute).Unix(),
		LastTestAt:     time.Now().Add(-30 * time.Minute).Unix(),
	}
}

func (d *demoDiag) RetryDLQ(_ context.Context, key string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.dlq = slices.DeleteFunc(d.dlq, func(x integration.DeadEvent) bool { return x.Key == key })
	d.recent = append([]integration.LogEntry{{ID: 105, Type: "node.down", Status: "delivered", At: time.Now().Unix(), Attempts: 1}}, d.recent...)
	return nil
}

func (d *demoDiag) DeleteDLQ(_ context.Context, key string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.dlq = slices.DeleteFunc(d.dlq, func(x integration.DeadEvent) bool { return x.Key == key })
	return nil
}

func (d *demoDiag) ClearDLQ(context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.dlq = nil
	return nil
}

type demoBot struct {
	mu     sync.Mutex
	ctx    context.Context
	jobs   *plus.Broadcasts
	chats  *plus.Chats
	users  *plus.Users
	log    *slog.Logger
	holder bool
}

func (b *demoBot) filter(key string, tariffs []string) []int64 {
	byTg, _, _ := b.users.Snapshot()
	var out []int64
	b.chats.Each(func(tg int64, ch plus.Chat) {
		if ch.Blocked != 0 {
			return
		}
		subs := byTg[tg]
		matchTariff := len(tariffs) == 0
		for _, s := range subs {
			if slices.Contains(tariffs, s.TariffName) {
				matchTariff = true
				break
			}
		}
		switch key {
		case "active":
			if !plus.Has(subs) || !matchTariff {
				return
			}
		case "expired":
			if len(subs) == 0 || plus.Has(subs) || !matchTariff {
				return
			}
		case "none":
			if len(subs) > 0 {
				return
			}
		case "all":
			if !matchTariff {
				return
			}
		}
		out = append(out, tg)
	})
	return out
}

func (b *demoBot) AudienceCounts() (map[string]int, bool) {
	return map[string]int{
		"all":     len(b.filter("all", nil)),
		"active":  len(b.filter("active", nil)),
		"expired": len(b.filter("expired", nil)),
		"none":    len(b.filter("none", nil)),
	}, true
}

func (b *demoBot) AudienceEstimate(key string, tariffs []string) (int, error) {
	return len(b.filter(key, tariffs)), nil
}

func (b *demoBot) StartBroadcast(ctx context.Context, j plus.Broadcast) (*plus.Broadcast, error) {
	if err := j.Valid(); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if cur, _ := b.jobs.Job(ctx); cur.Active() {
		return nil, fmt.Errorf("broadcast_busy")
	}
	to := b.filter(j.Audience, j.Tariffs)
	if len(to) == 0 {
		return nil, fmt.Errorf("broadcast_empty")
	}
	j.ID, j.Created, j.Total = plus.NewID(time.Now().Unix()), time.Now().Unix(), len(to)
	j.State, j.Started = plus.BcastRunning, time.Now().Unix()
	if j.At > time.Now().Unix()+30 {
		j.State, j.Started = plus.BcastScheduled, 0
	}
	if err := b.jobs.Save(ctx, &j); err != nil {
		return nil, err
	}
	if j.State == plus.BcastRunning {
		runCtx := b.ctx
		if runCtx == nil {
			runCtx = context.Background()
		}
		go func(j plus.Broadcast) {
			ticker := time.NewTicker(100 * time.Millisecond)
			defer ticker.Stop()
			for j.Sent+j.Blocked < j.Total {
				select {
				case <-runCtx.Done():
					return
				case <-ticker.C:
				}
				b.mu.Lock()
				cur, _ := b.jobs.Job(runCtx)
				if cur == nil || cur.ID != j.ID || cur.State != plus.BcastRunning {
					b.mu.Unlock()
					return
				}
				if (j.Sent+j.Blocked)%17 == 16 {
					j.Blocked++
				} else {
					j.Sent++
				}
				_ = b.jobs.Save(runCtx, &j)
				b.mu.Unlock()
			}
			b.mu.Lock()
			defer b.mu.Unlock()
			cur, _ := b.jobs.Job(runCtx)
			if cur == nil || cur.ID != j.ID || cur.State != plus.BcastRunning {
				return
			}
			j.State, j.Finished = plus.BcastDone, time.Now().Unix()
			_ = b.jobs.Done(runCtx, &j)
		}(j)
	}
	return &j, nil
}

func (b *demoBot) CancelBroadcast(ctx context.Context) (*plus.Broadcast, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	j, err := b.jobs.Job(ctx)
	if err != nil || !j.Active() {
		return j, err
	}
	j.State, j.Finished = plus.BcastCancelled, time.Now().Unix()
	return j, b.jobs.Done(ctx, j)
}

func (b *demoBot) TestMessage(_ context.Context, chat int64, m plus.Message) error {
	b.log.Info("demo test message", "chat", chat, "text", m.Text)
	return nil
}

func (b *demoBot) SendBackup(_ context.Context, chat int64, filename string, data []byte, caption string) error {
	b.log.Info("demo send backup", "chat", chat, "filename", filename, "bytes", len(data), "caption", caption)
	return nil
}

func (b *demoBot) Holds(context.Context) bool { return b.holder }
