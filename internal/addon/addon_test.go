package addon

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"mikanbot/internal/events"
	"mikanbot/internal/guard"
	"mikanbot/internal/integration"
	"mikanbot/internal/plus"
	"mikanbot/internal/plus/plustest"
	"mikanbot/internal/tgbot"
)

type fakeDiag struct {
	dlq    []integration.DeadEvent
	recent []integration.LogEntry
}

func (f *fakeDiag) Diagnostics(context.Context) integration.DiagnosticsView {
	return integration.DiagnosticsView{QueueCount: 1, DLQ: f.dlq, Recent: f.recent}
}
func (f *fakeDiag) RetryDLQ(_ context.Context, key string) error {
	var left []integration.DeadEvent
	for _, d := range f.dlq {
		if d.Key != key {
			left = append(left, d)
		}
	}
	f.dlq = left
	return nil
}
func (f *fakeDiag) DeleteDLQ(ctx context.Context, key string) error { return f.RetryDLQ(ctx, key) }
func (f *fakeDiag) ClearDLQ(context.Context) error {
	f.dlq = nil
	return nil
}

type fakeBroadcaster struct{}

func (fakeBroadcaster) StartBroadcast(context.Context, plus.Broadcast) (*plus.Broadcast, error) {
	return &plus.Broadcast{ID: "b1", State: plus.BcastRunning}, nil
}
func (fakeBroadcaster) CancelBroadcast(context.Context) (*plus.Broadcast, error) {
	return &plus.Broadcast{ID: "b1", State: plus.BcastCancelled}, nil
}
func (fakeBroadcaster) AudienceCounts() (map[string]int, bool) {
	return map[string]int{"all": 10, "active": 6, "expired": 2, "none": 2}, true
}
func (fakeBroadcaster) AudienceEstimate(_ string, tariffs []string) (int, error) {
	if len(tariffs) > 0 {
		return 3, nil
	}
	return 6, nil
}
func (fakeBroadcaster) TestMessage(context.Context, int64, plus.Message) error { return nil }
func (fakeBroadcaster) Holds(context.Context) bool                             { return true }

func TestAddonAuthSecurityHeadersAndRPC(t *testing.T) {
	_, kvSrv := plustest.NewKV("kvtok")
	defer kvSrv.Close()
	kv := plus.NewKV(kvSrv.URL+"/panel/v2", "kvtok", nil)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	set := plus.NewStore(kv, log)
	_ = set.Load(context.Background())
	menu := plus.NewMenu(kv, log)
	_ = menu.Load(context.Background())
	auto := plus.NewAuto(kv, log, time.Now)
	_ = auto.Load(context.Background())
	chats := plus.NewChats(kv, log, time.Now)
	_ = chats.Load(context.Background())
	stats := plus.NewStats(kv, log, time.Now)
	diag := &fakeDiag{
		dlq: []integration.DeadEvent{{Key: "00000000000000000042", Event: events.Event{ID: 42, Type: "node.down"}, Attempts: 8, LastErr: "timeout"}},
	}

	h := Handler(Deps{
		ID:           "mikan-tg-bot",
		Token:        "admintoken",
		Version:      "1.0.0",
		Set:          set,
		Log:          log,
		Texts:        tgbot.TextEntries,
		Menu:         menu,
		Auto:         auto,
		Chats:        chats,
		Bot:          fakeBroadcaster{},
		Jobs:         plus.NewBroadcasts(kv),
		Vars:         tgbot.Vars,
		Stats:        stats,
		WebhookDiag:  diag,
		GuardMetrics: func() guard.Metrics { return guard.Metrics{DroppedNonPrivate: 2, RateLimited: 5} },
	})

	// 1. Unauthorized request must fail with 401.
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/v2/info", nil))
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("unauth /v2/info = %d, want 401", rr.Code)
	}

	// 2. UI index returns CSP + nosniff headers.
	req := httptest.NewRequest(http.MethodGet, "/ui/index.html", nil)
	req.Header.Set("Authorization", "Bearer admintoken")
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("/ui/index.html = %d, want 200", rr.Code)
	}
	if rr.Header().Get("Content-Security-Policy") == "" || rr.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing security headers on /ui/index.html: %+v", rr.Header())
	}

	// 3. Path traversal attempt must return 404.
	req = httptest.NewRequest(http.MethodGet, "/ui/../../go.mod", nil)
	req.Header.Set("Authorization", "Bearer admintoken")
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("path traversal status = %d, want 404", rr.Code)
	}

	callRPC := func(method, path string, body any) *httptest.ResponseRecorder {
		rawBody, _ := json.Marshal(body)
		payload, _ := json.Marshal(rpcCall{Method: method, Path: path, Body: rawBody})
		req := httptest.NewRequest(http.MethodPost, "/v2/ui/rpc", bytes.NewReader(payload))
		req.Header.Set("Authorization", "Bearer admintoken")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 4. Broadcast tariff estimate RPC.
	rr = callRPC("POST", "/broadcast/estimate", map[string]any{"audience": "active", "tariffs": []string{"Pro"}})
	if rr.Code != http.StatusOK {
		t.Fatalf("estimate = %d: %s", rr.Code, rr.Body.String())
	}
	var est struct{ Count int }
	_ = json.Unmarshal(rr.Body.Bytes(), &est)
	if est.Count != 3 {
		t.Fatalf("estimate count = %d, want 3", est.Count)
	}

	// 5. Diagnostics + DLQ retry RPC.
	rr = callRPC("GET", "/diagnostics", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("diagnostics = %d", rr.Code)
	}
	var dv diagnosticsResponse
	_ = json.Unmarshal(rr.Body.Bytes(), &dv)
	if len(dv.Webhook.DLQ) != 1 || dv.Guard.RateLimited != 5 {
		t.Fatalf("unexpected diagnostics: %+v", dv)
	}

	rr = callRPC("POST", "/dlq/retry", map[string]string{"key": "00000000000000000042"})
	if rr.Code != http.StatusOK {
		t.Fatalf("dlq retry = %d", rr.Code)
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &dv)
	if len(dv.Webhook.DLQ) != 0 {
		t.Fatalf("DLQ should be empty after retry, got %+v", dv.Webhook.DLQ)
	}

	// 6. Save starter menu + emoji library and verify export/import roundtrip.
	rr = callRPC("PUT", "/menu", plus.StarterMenu())
	if rr.Code != http.StatusOK {
		t.Fatalf("PUT /menu = %d: %s", rr.Code, rr.Body.String())
	}
	s := plus.Default()
	s.Look.Library = []plus.EmojiItem{{ID: "5400060968216599913", Name: "Подписка", Char: "💎"}}
	rr = callRPC("PUT", "/settings", s)
	if rr.Code != http.StatusOK {
		t.Fatalf("PUT /settings = %d: %s", rr.Code, rr.Body.String())
	}
	rr = callRPC("GET", "/export", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /export = %d", rr.Code)
	}
	var exp bundle
	_ = json.Unmarshal(rr.Body.Bytes(), &exp)
	rr = callRPC("POST", "/import", exp)
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /import = %d: %s", rr.Code, rr.Body.String())
	}
}
