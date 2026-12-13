// Package addon serves Mikan Protocol 2 endpoints (/v2/info, /v2/health, /v2/ui/rpc),
// the embedded 5-tab admin UI (/ui/*), and the signed webhook endpoint (/webhooks/mikan).
package addon

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"mikanbot/internal/guard"
	"mikanbot/internal/integration"
	"mikanbot/internal/plus"
)

//go:embed ui
var uiFiles embed.FS

const (
	maxRPCBody = 1 << 20 // 1 MiB for large configs and chat imports
	maxImport  = 10000
	bundleKind = "mikan-tg-bot-settings"
)

type WebhookDiagnostics interface {
	Diagnostics(ctx context.Context) integration.DiagnosticsView
	RetryDLQ(ctx context.Context, key string) error
	DeleteDLQ(ctx context.Context, key string) error
	ClearDLQ(ctx context.Context) error
}

type Broadcaster interface {
	StartBroadcast(ctx context.Context, j plus.Broadcast) (*plus.Broadcast, error)
	CancelBroadcast(ctx context.Context) (*plus.Broadcast, error)
	AudienceCounts() (map[string]int, bool)
	AudienceEstimate(key string, tariffs []string) (int, error)
	TestMessage(ctx context.Context, chat int64, m plus.Message) error
	Holds(ctx context.Context) bool
}

type DocumentSender interface {
	SendBackup(ctx context.Context, chat int64, filename string, data []byte, caption string) error
}

type Deps struct {
	WebhookURL      string
	Connection      *integration.Connection
	Webhook         http.Handler
	WebhookDiag     WebhookDiagnostics
	ID              string
	State           string
	Token           string
	Version         string
	Set             *plus.Store
	Log             *slog.Logger
	Refused         func() (string, time.Time)
	MediaError      func() (string, time.Time)
	ClearMediaError func()
	Texts           func() []plus.TextEntry
	Saved           func(ctx context.Context)
	Menu            *plus.Doc[plus.Menu]
	Auto            *plus.Doc[plus.Auto]
	Chats           *plus.Chats
	Users           *plus.Users
	Bot             Broadcaster
	Jobs            *plus.Broadcasts
	Vars            any
	Stats           *plus.Stats
	BuiltinDefaults func(ctx context.Context) map[string]string
	PanelNotify     func(ctx context.Context) map[string]bool
	Brand           func(ctx context.Context) string
	GuardMetrics    func() guard.Metrics
}

func Serve(ctx context.Context, listen string, d Deps) error {
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	if d.WebhookURL == "" {
		d.WebhookURL = "http://" + net.JoinHostPort("127.0.0.1", port) + "/webhooks/mikan"
	}
	srv := &http.Server{
		Handler:           Handler(d),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
	serveCtx, serveCancel := context.WithCancel(ctx)
	defer serveCancel()
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-serveCtx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	err = srv.Serve(ln)
	serveCancel()
	<-shutdownDone
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func Handler(d Deps) http.Handler {
	tok := &tokenCache{path: d.State, id: d.ID, fixed: d.Token}
	sc := &statusCache{}
	files, _ := fs.Sub(uiFiles, "ui")
	etags := map[string]string{}
	_ = fs.WalkDir(files, ".", func(p string, e fs.DirEntry, err error) error {
		if err == nil && !e.IsDir() {
			b, _ := fs.ReadFile(files, p)
			sum := sha256.Sum256(b)
			etags[p] = `"` + hex.EncodeToString(sum[:8]) + `"`
		}
		return nil
	})
	name := map[string]string{"ru": "Telegram-бот подписчиков", "en": "Telegram Subscribers Bot"}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v2/info", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"id": d.ID, "protocol": 2, "version": d.Version, "kind": "bot", "mode": "http",
			"name": name,
			"description": map[string]string{
				"ru": "Конструктор меню с интерактивным превью, сегментированные рассылки, автосообщения, вебхуки с очередью повторов (DLQ) и защита от флуда.",
				"en": "Visual menu builder with interactive preview, tariff-segmented broadcasts, automations, reliable webhooks with DLQ, and anti-abuse protection.",
			},
			"ui": map[string]any{"entry": "/ui/index.html", "title": name},
		})
	})
	mux.HandleFunc("GET /v2/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("GET /ui/{file...}", func(w http.ResponseWriter, r *http.Request) {
		file := r.PathValue("file")
		if file == "" {
			file = "index.html"
		}
		file = strings.TrimPrefix(path.Clean("/"+file), "/")
		b, err := fs.ReadFile(files, file)
		if err != nil {
			writeJSON(w, http.StatusNotFound, apiError{Code: "not_found"})
			return
		}
		tag := etags[file]
		w.Header().Set("ETag", tag)
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; font-src 'self' data:; img-src 'self' https: data:; style-src 'self' 'unsafe-inline'; script-src 'self'; frame-ancestors 'self'; base-uri 'none'; object-src 'none'")
		if r.Header.Get("If-None-Match") == tag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		var ct string
		switch strings.ToLower(path.Ext(file)) {
		case ".woff2":
			ct = "font/woff2"
		case ".svg":
			ct = "image/svg+xml"
		default:
			ct = mime.TypeByExtension(path.Ext(file))
		}
		if ct == "" {
			ct = "application/octet-stream"
		}
		w.Header().Set("Content-Type", ct)
		_, _ = w.Write(b)
	})
	mux.HandleFunc("POST /v2/ui/rpc", func(w http.ResponseWriter, r *http.Request) { rpc(w, r, d, sc) })
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "..") || strings.Contains(r.URL.RawPath, "..") {
			writeJSON(w, http.StatusNotFound, apiError{Code: "not_found"})
			return
		}
		if r.URL.Path == "/webhooks/mikan" && d.Webhook != nil {
			d.Webhook.ServeHTTP(w, r)
			return
		}
		got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || !tok.matches(got) {
			writeJSON(w, http.StatusUnauthorized, apiError{Code: "unauthorized", Message: "bad token"})
			return
		}
		mux.ServeHTTP(w, r)
	})
}

type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Field   string `json:"field,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type rpcCall struct {
	Method string          `json:"method"`
	Path   string          `json:"path"`
	Body   json.RawMessage `json:"body"`
}

type refusedView struct {
	Text string `json:"text"`
	At   int64  `json:"at"`
}

type chatsView struct {
	Loaded  bool `json:"loaded"`
	Total   int  `json:"total"`
	Blocked int  `json:"blocked"`
}

type statusView struct {
	WebhookURL       string                `json:"webhook_url"`
	SubscribersReady bool                  `json:"subscribers_ready"`
	SDKReady         bool                  `json:"sdk_ready"`
	HookReady        bool                  `json:"hook_ready"`
	HookTypes        []string              `json:"hook_types"`
	Version          string                `json:"version"`
	Brand            string                `json:"brand,omitempty"`
	Loaded           bool                  `json:"loaded"`
	Settings         *plus.Settings        `json:"settings"`
	Defaults         plus.Settings         `json:"defaults"`
	StarterMenu      plus.Menu             `json:"starter_menu"`
	Buttons          []plus.Button         `json:"buttons"`
	Styles           []string              `json:"styles"`
	Refused          *refusedView          `json:"refused,omitempty"`
	MediaError       *refusedView          `json:"media_error,omitempty"`
	Texts            []plus.TextEntry      `json:"texts"`
	Menu             *plus.Menu            `json:"menu"`
	Auto             *plus.Auto            `json:"auto"`
	Doings           []plus.Doing          `json:"doings"`
	Triggers         []plus.Trigger        `json:"triggers"`
	Audiences        []plus.Audience       `json:"audiences"`
	Vars             any                   `json:"vars"`
	Chats            chatsView             `json:"chats"`
	Holder           bool                  `json:"holder"`
	Builtins         []plus.BuiltinMsg     `json:"builtins"`
	BuiltinDefaults  map[string]string     `json:"builtin_defaults"`
	PanelNotify      map[string]bool       `json:"panel_notify"`
	Stats            map[string]plus.Count `json:"stats"`
	Tariffs          []string              `json:"tariffs"`
	GuardMetrics     guard.Metrics         `json:"guard_metrics"`
}

type diagnosticsResponse struct {
	SDKReady  bool                        `json:"sdk_ready"`
	HookReady bool                        `json:"hook_ready"`
	Holder    bool                        `json:"holder"`
	Chats     chatsView                   `json:"chats"`
	Guard     guard.Metrics               `json:"guard"`
	Refused   *refusedView                `json:"refused,omitempty"`
	MediaErr  *refusedView                `json:"media_error,omitempty"`
	Webhook   integration.DiagnosticsView `json:"webhook"`
}

type statusCache struct {
	mu              sync.Mutex
	at              time.Time
	sdkReady        bool
	brand           string
	builtinDefaults map[string]string
	panelNotify     map[string]bool
	tariffs         []string
}

const statusCacheTTL = 20 * time.Second

func (sc *statusCache) invalidate() {
	if sc == nil {
		return
	}
	sc.mu.Lock()
	sc.at = time.Time{}
	sc.mu.Unlock()
}

func status(ctx context.Context, d Deps, sc *statusCache) statusView {
	v := statusView{
		Version:     d.Version,
		Loaded:      d.Set.Loaded(),
		Settings:    d.Set.Get(),
		Defaults:    plus.Default(),
		StarterMenu: plus.StarterMenu(),
		Buttons:     append([]plus.Button(nil), plus.Buttons...),
		Styles:      plus.Styles,
		WebhookURL:  d.WebhookURL,
		HookTypes:   plus.HookTypes,
		Texts:       []plus.TextEntry{},
		Doings:      plus.Doings,
		Triggers:    plus.Triggers,
		Audiences:   plus.Audiences,
		Vars:        d.Vars,
		Builtins:    plus.Builtins,
		Stats:       d.Stats.All(),
		Tariffs:     []string{},
		Holder:      true,
	}
	if d.Connection != nil {
		cfg, _ := d.Connection.Get(ctx)
		v.SDKReady = cfg.Key != ""
		v.HookReady = cfg.Secret != ""
	}
	if d.Texts != nil {
		v.Texts = d.Texts()
	}
	if d.Refused != nil {
		if text, at := d.Refused(); text != "" {
			v.Refused = &refusedView{Text: text, At: at.Unix()}
		}
	}
	if d.MediaError != nil {
		if text, at := d.MediaError(); text != "" {
			v.MediaError = &refusedView{Text: text, At: at.Unix()}
		}
	}
	if d.Users != nil {
		if _, at, err := d.Users.Snapshot(); err == nil {
			v.SubscribersReady = !at.IsZero()
		}
	}

	// Serve slow panel/SDK metadata from a short TTL cache so 15s UI refreshes stay instant.
	cacheHit := false
	if sc != nil {
		sc.mu.Lock()
		if !sc.at.IsZero() && time.Since(sc.at) < statusCacheTTL && sc.sdkReady == v.SDKReady {
			v.Brand = sc.brand
			v.BuiltinDefaults = sc.builtinDefaults
			v.PanelNotify = sc.panelNotify
			if len(sc.tariffs) > 0 {
				v.Tariffs = slices.Clone(sc.tariffs)
			}
			cacheHit = true
		}
		sc.mu.Unlock()
	}
	if !cacheHit {
		allOK := true
		if d.Brand != nil && v.SDKReady {
			bctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			v.Brand = strings.TrimSpace(d.Brand(bctx))
			if bctx.Err() != nil {
				allOK = false
			}
			cancel()
		}
		if d.BuiltinDefaults != nil {
			bctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			v.BuiltinDefaults = d.BuiltinDefaults(bctx)
			if d.PanelNotify != nil {
				v.PanelNotify = d.PanelNotify(bctx)
			}
			if bctx.Err() != nil {
				allOK = false
			}
			cancel()
		} else if d.PanelNotify != nil {
			bctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			v.PanelNotify = d.PanelNotify(bctx)
			if bctx.Err() != nil {
				allOK = false
			}
			cancel()
		}
		var sdkTariffs []string
		if d.Connection != nil && v.SDKReady && d.Users != nil {
			tctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			if names, err := d.Users.TariffNames(tctx); err == nil {
				clean := make([]string, 0, len(names))
				for _, n := range names {
					if n = strings.TrimSpace(n); n != "" {
						clean = append(clean, n)
					}
				}
				slices.Sort(clean)
				sdkTariffs = slices.Compact(clean)
				v.Tariffs = slices.Clone(sdkTariffs)
			} else {
				allOK = false
			}
			cancel()
		}
		if len(v.Tariffs) == 0 && d.Users != nil {
			if byTg, _, err := d.Users.Snapshot(); err == nil {
				seen := map[string]bool{}
				for _, subs := range byTg {
					for _, s := range subs {
						if s.TariffName != "" && !seen[s.TariffName] {
							seen[s.TariffName] = true
							v.Tariffs = append(v.Tariffs, s.TariffName)
						}
					}
				}
				slices.Sort(v.Tariffs)
			}
		}
		if sc != nil && allOK {
			sc.mu.Lock()
			sc.at = time.Now()
			sc.sdkReady = v.SDKReady
			sc.brand = v.Brand
			sc.builtinDefaults = v.BuiltinDefaults
			sc.panelNotify = v.PanelNotify
			sc.tariffs = sdkTariffs
			sc.mu.Unlock()
		}
	}
	if len(v.Tariffs) == 0 && d.Users != nil {
		if byTg, _, err := d.Users.Snapshot(); err == nil {
			seen := map[string]bool{}
			for _, subs := range byTg {
				for _, s := range subs {
					if s.TariffName != "" && !seen[s.TariffName] {
						seen[s.TariffName] = true
						v.Tariffs = append(v.Tariffs, s.TariffName)
					}
				}
			}
			slices.Sort(v.Tariffs)
		}
	}
	if d.Bot != nil {
		hctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		v.Holder = d.Bot.Holds(hctx)
		cancel()
	}
	if d.Menu != nil {
		v.Menu = d.Menu.Get()
	}
	if d.Auto != nil {
		v.Auto = d.Auto.Get()
	}
	if d.Chats != nil {
		v.Chats.Loaded = d.Chats.Loaded()
		v.Chats.Total, v.Chats.Blocked = d.Chats.Counts()
	}
	if d.GuardMetrics != nil {
		v.GuardMetrics = d.GuardMetrics()
	}
	return v
}

func diagnostics(ctx context.Context, d Deps) diagnosticsResponse {
	res := diagnosticsResponse{
		Holder: true,
		Webhook: integration.DiagnosticsView{
			DLQ:    []integration.DeadEvent{},
			Recent: []integration.LogEntry{},
		},
	}
	if d.Connection != nil {
		cfg, _ := d.Connection.Get(ctx)
		res.SDKReady = cfg.Key != ""
		res.HookReady = cfg.Secret != ""
	}
	if d.Bot != nil {
		hctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		res.Holder = d.Bot.Holds(hctx)
		cancel()
	}
	if d.Chats != nil {
		res.Chats.Loaded = d.Chats.Loaded()
		res.Chats.Total, res.Chats.Blocked = d.Chats.Counts()
	}
	if d.GuardMetrics != nil {
		res.Guard = d.GuardMetrics()
	}
	if d.Refused != nil {
		if text, at := d.Refused(); text != "" {
			res.Refused = &refusedView{Text: text, At: at.Unix()}
		}
	}
	if d.MediaError != nil {
		if text, at := d.MediaError(); text != "" {
			res.MediaErr = &refusedView{Text: text, At: at.Unix()}
		}
	}
	if d.WebhookDiag != nil {
		res.Webhook = d.WebhookDiag.Diagnostics(ctx)
	}
	return res
}

type broadcastView struct {
	Job     *plus.Broadcast  `json:"job"`
	History []plus.Broadcast `json:"history"`
	Counts  map[string]int   `json:"counts"`
	UsersOK bool             `json:"users_ok"`
}

func broadcastStatus(ctx context.Context, d Deps) (broadcastView, error) {
	v := broadcastView{History: []plus.Broadcast{}, Counts: map[string]int{}}
	if d.Jobs == nil || d.Bot == nil {
		return v, nil
	}
	j, err := d.Jobs.Job(ctx)
	if err != nil {
		return v, err
	}
	v.Job = j
	if h, err := d.Jobs.History(ctx); err == nil {
		v.History = h
	}
	v.Counts, v.UsersOK = d.Bot.AudienceCounts()
	return v, nil
}

func rpc(w http.ResponseWriter, r *http.Request, d Deps, sc *statusCache) {
	var c rpcCall
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRPCBody)).Decode(&c); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, apiError{Code: "too_large", Message: "размер запроса превысил 1 МБ"})
			return
		}
		writeJSON(w, http.StatusBadRequest, apiError{Code: "bad_request", Message: "ожидался корректный JSON (до 1 МБ)"})
		return
	}
	switch c.Method + " " + c.Path {
	case "PUT /integration":
		if d.Connection == nil {
			writeJSON(w, http.StatusServiceUnavailable, apiError{Code: "unavailable", Message: "интеграция недоступна в демо-режиме"})
			return
		}
		var input integration.Credentials
		if !decodeBody(w, c.Body, &input) {
			return
		}
		if err := d.Connection.Save(r.Context(), input); err != nil {
			writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "integration", Message: err.Error()})
			return
		}
		sc.invalidate()
		cfg, _ := d.Connection.Get(r.Context())
		if cfg.Key != "" && d.Users != nil {
			d.Users.Wake()
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true, "sdk_ready": cfg.Key != "", "hook_ready": cfg.Secret != ""})

	case "GET /status":
		writeJSON(w, http.StatusOK, status(r.Context(), d, sc))

	case "GET /diagnostics":
		writeJSON(w, http.StatusOK, diagnostics(r.Context(), d))

	case "POST /dlq/retry":
		if d.WebhookDiag == nil {
			writeJSON(w, http.StatusServiceUnavailable, apiError{Code: "unavailable"})
			return
		}
		var in struct {
			Key string `json:"key"`
		}
		if !decodeBody(w, c.Body, &in) {
			return
		}
		if err := d.WebhookDiag.RetryDLQ(r.Context(), in.Key); err != nil {
			writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "dlq", Message: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, diagnostics(r.Context(), d))

	case "POST /dlq/delete":
		if d.WebhookDiag == nil {
			writeJSON(w, http.StatusServiceUnavailable, apiError{Code: "unavailable"})
			return
		}
		var in struct {
			Key string `json:"key"`
		}
		if !decodeBody(w, c.Body, &in) {
			return
		}
		if err := d.WebhookDiag.DeleteDLQ(r.Context(), in.Key); err != nil {
			writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "dlq", Message: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, diagnostics(r.Context(), d))

	case "POST /dlq/clear":
		if d.WebhookDiag == nil {
			writeJSON(w, http.StatusServiceUnavailable, apiError{Code: "unavailable"})
			return
		}
		if err := d.WebhookDiag.ClearDLQ(r.Context()); err != nil {
			writeJSON(w, http.StatusInternalServerError, apiError{Code: "dlq", Message: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, diagnostics(r.Context(), d))

	case "PUT /settings":
		var next plus.Settings
		if !decodeBody(w, c.Body, &next) {
			return
		}
		if _, err := d.Set.Save(r.Context(), next); err != nil {
			saveFailed(w, d, "settings", err)
			return
		}
		sc.invalidate()
		d.Log.Info("settings saved")
		if d.Saved != nil {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				d.Saved(ctx)
			}()
		}
		writeJSON(w, http.StatusOK, status(r.Context(), d, sc))

	case "PUT /menu":
		if d.Menu == nil {
			writeJSON(w, http.StatusServiceUnavailable, apiError{Code: "unavailable", Message: "конструктор меню недоступен"})
			return
		}
		var next plus.Menu
		if !decodeBody(w, c.Body, &next) {
			return
		}
		if _, err := d.Menu.Save(r.Context(), next, func(m *plus.Menu, t int64) { m.Saved = t }); err != nil {
			saveFailed(w, d, "menu", err)
			return
		}
		if d.ClearMediaError != nil {
			d.ClearMediaError()
		}
		d.Log.Info("menu saved")
		writeJSON(w, http.StatusOK, status(r.Context(), d, sc))

	case "PUT /auto":
		if d.Auto == nil {
			writeJSON(w, http.StatusServiceUnavailable, apiError{Code: "unavailable", Message: "автоматизации недоступны"})
			return
		}
		var next plus.Auto
		if !decodeBody(w, c.Body, &next) {
			return
		}
		if _, err := d.Auto.Save(r.Context(), next, func(a *plus.Auto, t int64) { a.Saved = t }); err != nil {
			saveFailed(w, d, "auto", err)
			return
		}
		d.Log.Info("automations saved")
		writeJSON(w, http.StatusOK, status(r.Context(), d, sc))

	case "GET /broadcast":
		v, err := broadcastStatus(r.Context(), d)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, apiError{Code: "panel", Message: "панель не ответила: " + err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, v)

	case "POST /broadcast/estimate":
		if d.Bot == nil {
			writeJSON(w, http.StatusServiceUnavailable, apiError{Code: "unavailable", Message: "рассылки недоступны"})
			return
		}
		var in struct {
			Audience string   `json:"audience"`
			Tariffs  []string `json:"tariffs"`
		}
		if !decodeBody(w, c.Body, &in) {
			return
		}
		n, err := d.Bot.AudienceEstimate(in.Audience, in.Tariffs)
		if err != nil {
			broadcastFailed(w, d, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]int{"count": n})

	case "POST /broadcast":
		if d.Bot == nil {
			writeJSON(w, http.StatusServiceUnavailable, apiError{Code: "unavailable", Message: "рассылки недоступны"})
			return
		}
		var j plus.Broadcast
		if !decodeBody(w, c.Body, &j) {
			return
		}
		if _, err := d.Bot.StartBroadcast(r.Context(), j); err != nil {
			broadcastFailed(w, d, err)
			return
		}
		v, _ := broadcastStatus(r.Context(), d)
		writeJSON(w, http.StatusOK, v)

	case "POST /broadcast/cancel":
		if d.Bot == nil {
			writeJSON(w, http.StatusServiceUnavailable, apiError{Code: "unavailable", Message: "рассылки недоступны"})
			return
		}
		if _, err := d.Bot.CancelBroadcast(r.Context()); err != nil {
			broadcastFailed(w, d, err)
			return
		}
		v, _ := broadcastStatus(r.Context(), d)
		writeJSON(w, http.StatusOK, v)

	case "POST /chats/import":
		if d.Chats == nil {
			writeJSON(w, http.StatusServiceUnavailable, apiError{Code: "unavailable", Message: "хранилище чатов недоступно"})
			return
		}
		var in struct {
			IDs []int64 `json:"ids"`
		}
		if !decodeBody(w, c.Body, &in) {
			return
		}
		if len(in.IDs) > maxImport {
			writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "invalid", Message: "за один раз — не больше 10 000 ID"})
			return
		}
		if !d.Chats.Loaded() {
			writeJSON(w, http.StatusServiceUnavailable, apiError{Code: "loading", Message: "список чатов ещё загружается"})
			return
		}
		added := d.Chats.Seed(in.IDs)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			d.Chats.Flush(ctx)
		}()
		total, blocked := d.Chats.Counts()
		d.Log.Info("chats imported", "sent", len(in.IDs), "added", added, "total", total)
		writeJSON(w, http.StatusOK, map[string]int{"added": added, "total": total, "blocked": blocked})

	case "GET /export":
		writeJSON(w, http.StatusOK, exportOf(d))

	case "POST /export/telegram":
		sender, ok := d.Bot.(DocumentSender)
		if !ok || sender == nil {
			writeJSON(w, http.StatusServiceUnavailable, apiError{Code: "unavailable", Message: "отправка файла в Telegram недоступна"})
			return
		}
		var in struct {
			Chat int64 `json:"chat"`
		}
		if len(c.Body) > 0 && !decodeBody(w, c.Body, &in) {
			return
		}
		chat := in.Chat
		if chat <= 0 && d.Set != nil {
			chat = d.Set.Get().TestChat
		}
		if chat <= 0 {
			writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "invalid", Message: "Укажите свой Telegram ID в блоке «Тестовые сообщения» (вкладка «API и вебхуки»)"})
			return
		}
		raw, err := json.MarshalIndent(exportOf(d), "", "  ")
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, apiError{Code: "internal", Message: "не удалось собрать JSON"})
			return
		}
		filename := "mikan-tg-bot-settings-" + time.Now().UTC().Format("2006-01-02") + ".json"
		caption := "Бэкап настроек mikan-tg-bot"
		if d.Version != "" {
			caption += " (" + d.Version + ")"
		}
		if err := sender.SendBackup(r.Context(), chat, filename, raw, caption); err != nil {
			broadcastFailed(w, d, err)
			return
		}
		d.Log.Info("settings backup sent to telegram", "chat", chat, "bytes", len(raw))
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "filename": filename})

	case "POST /import":
		var in bundle
		if !decodeBody(w, c.Body, &in) {
			return
		}
		if err := importBundle(r.Context(), d, in); err != nil {
			saveFailed(w, d, "import", err)
			return
		}
		sc.invalidate()
		if d.ClearMediaError != nil {
			d.ClearMediaError()
		}
		d.Log.Info("settings bundle imported")
		if in.Settings != nil && d.Saved != nil {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				d.Saved(ctx)
			}()
		}
		writeJSON(w, http.StatusOK, status(r.Context(), d, sc))

	case "POST /test":
		if d.Bot == nil {
			writeJSON(w, http.StatusServiceUnavailable, apiError{Code: "unavailable", Message: "бот недоступен"})
			return
		}
		var in struct {
			Chat    int64        `json:"chat"`
			Message plus.Message `json:"message"`
		}
		if !decodeBody(w, c.Body, &in) {
			return
		}
		in.Message.Normalize()
		if err := in.Message.Valid("message", "сообщение"); err != nil {
			saveFailed(w, d, "test", err)
			return
		}
		if in.Chat <= 0 {
			writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "invalid", Field: "test_chat", Message: "укажите свой Telegram ID"})
			return
		}
		tctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		if err := d.Bot.TestMessage(tctx, in.Chat, in.Message); err != nil {
			if err.Error() == "not_holder" {
				writeJSON(w, http.StatusConflict, apiError{Code: "not_holder", Message: notHolderText})
				return
			}
			writeJSON(w, http.StatusBadGateway, apiError{Code: "telegram", Message: telegramText(err)})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})

	default:
		writeJSON(w, http.StatusNotFound, apiError{Code: "not_found", Message: c.Method + " " + c.Path})
	}
}

type bundle struct {
	Kind     string         `json:"kind"`
	Settings *plus.Settings `json:"settings"`
	Menu     *plus.Menu     `json:"menu"`
	Auto     *plus.Auto     `json:"auto"`
}

func exportOf(d Deps) bundle {
	b := bundle{Kind: bundleKind, Settings: d.Set.Get()}
	if d.Menu != nil {
		b.Menu = d.Menu.Get()
	}
	if d.Auto != nil {
		b.Auto = d.Auto.Get()
	}
	return b
}

func importBundle(ctx context.Context, d Deps, in bundle) error {
	if in.Kind != bundleKind {
		return &plus.FieldError{Field: "import", Message: "неподдерживаемый формат: нужен файл из «Выгрузить настройки» этого бота"}
	}
	// Pre-validate every section (including custom text checks and 64 KiB KV caps) before writing anything.
	if in.Settings != nil {
		if err := d.Set.Validate(*in.Settings); err != nil {
			return err
		}
	}
	if in.Menu != nil && d.Menu != nil {
		if err := d.Menu.Validate(*in.Menu); err != nil {
			return err
		}
	}
	if in.Auto != nil && d.Auto != nil {
		a := *in.Auto
		for i := range a.Rules {
			a.Rules[i].Created = 0
		}
		if err := d.Auto.Validate(a); err != nil {
			return err
		}
	}
	if in.Settings != nil {
		if _, err := d.Set.Save(ctx, *in.Settings); err != nil {
			return err
		}
	}
	if in.Menu != nil && d.Menu != nil {
		if _, err := d.Menu.Save(ctx, *in.Menu, func(m *plus.Menu, t int64) { m.Saved = t }); err != nil {
			return err
		}
	}
	if in.Auto != nil && d.Auto != nil {
		a := *in.Auto
		for i := range a.Rules {
			a.Rules[i].Created = 0
		}
		if _, err := d.Auto.Save(ctx, a, func(x *plus.Auto, t int64) { x.Saved = t }); err != nil {
			return err
		}
	}
	return nil
}

func decodeBody(w http.ResponseWriter, body json.RawMessage, v any) bool {
	if err := json.Unmarshal(body, v); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Code: "bad_request", Message: "ошибка чтения JSON: " + err.Error()})
		return false
	}
	return true
}

func saveFailed(w http.ResponseWriter, d Deps, what string, err error) {
	var fe *plus.FieldError
	if errors.As(err, &fe) {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "invalid", Message: fe.Message, Field: fe.Field})
		return
	}
	d.Log.Warn("save failed", "what", what, "err", err)
	writeJSON(w, http.StatusInternalServerError, apiError{Code: "save_failed", Message: "не удалось сохранить данные в панель"})
}

func broadcastFailed(w http.ResponseWriter, d Deps, err error) {
	var fe *plus.FieldError
	switch {
	case errors.As(err, &fe):
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "invalid", Message: fe.Message, Field: fe.Field})
	case err.Error() == "broadcast_busy":
		writeJSON(w, http.StatusConflict, apiError{Code: "busy", Message: "уже идёт рассылка: дождитесь завершения или остановите её"})
	case err.Error() == "broadcast_users":
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "users", Message: "для фильтра по подпискам и тарифам проверьте подключение SDK и дождитесь загрузки подписчиков"})
	case err.Error() == "not_holder":
		writeJSON(w, http.StatusConflict, apiError{Code: "not_holder", Message: notHolderText})
	case err.Error() == "broadcast_empty":
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Code: "empty", Message: "в выбранном сегменте нет получателей"})
	default:
		d.Log.Warn("broadcast failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Code: "failed", Message: "не получилось: " + err.Error()})
	}
}

const notHolderText = "бот сейчас у другого аддона: в «Аддоны» нажмите «Отдать бота», чтобы он мог писать в Telegram"

func telegramText(err error) string {
	s := err.Error()
	switch {
	case strings.Contains(s, "403"):
		return "Telegram не доставил: этот аккаунт не запускал бота или заблокировал его"
	case strings.Contains(s, "chat not found"):
		return "Telegram не знает такой чат: проверьте ID и что вы запускали бота"
	case strings.Contains(s, "wrong file") || strings.Contains(s, "failed to get HTTP URL content") || strings.Contains(s, "wrong type of the web page"):
		return "Telegram не смог загрузить вложение по этому адресу"
	}
	return "Telegram ответил: " + s
}

type tokenCache struct {
	path, id string
	fixed    string
	mu       sync.Mutex
	token    string
	mod      time.Time
	size     int64
	checked  time.Time
}

func (t *tokenCache) matches(got string) bool {
	if t.fixed != "" {
		return eq(got, t.fixed)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	since := time.Since(t.checked)
	if since > 2*time.Second || (!eq(got, t.token) && since > 200*time.Millisecond) {
		t.reload(!eq(got, t.token))
	}
	return t.token != "" && eq(got, t.token)
}

func eq(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

func (t *tokenCache) reload(force bool) {
	t.checked = time.Now()
	fi, err := os.Stat(t.path)
	if err != nil {
		t.token, t.mod, t.size = "", time.Time{}, 0
		return
	}
	if !force && fi.ModTime().Equal(t.mod) && fi.Size() == t.size {
		return
	}
	f, err := os.Open(t.path)
	if err != nil {
		return
	}
	defer f.Close()
	var st struct {
		Adapters map[string]struct {
			Token  string `json:"token"`
			Source string `json:"source"`
		} `json:"adapters"`
	}
	if json.NewDecoder(io.LimitReader(f, 1<<20)).Decode(&st) != nil {
		return
	}
	a, ok := st.Adapters[t.id]
	if !ok || a.Source != "external" {
		t.token, t.mod, t.size = "", fi.ModTime(), fi.Size()
		return
	}
	t.token, t.mod, t.size = a.Token, fi.ModTime(), fi.Size()
}
