package main

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"mikanbot/internal/guard"
	"mikanbot/internal/plus"
	"mikanbot/internal/tgate"
	"mikanbot/internal/tgbot"
)

var (
	version = "dev"
	addonID = "mikan-tg-bot"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	sock := cmp.Or(os.Getenv("MIKAN_SDK_SOCKET"), os.Getenv("SUBS_SDK_SOCKET"))
	if sock == "" {
		log.Error("start the bot via npm start so the SDK bridge socket is available")
		os.Exit(2)
	}
	log.Info("mikan-tg-bot starting", "version", version, "id", addonID)
	page := pageOfEnv()
	run := func(ctx context.Context, ac access) {
		a := newAddon(ac.panelURL, ac.panelToken, ac.botURL, ac.botToken, log)
		a.plus(ac, page, sock)
		a.Run(ctx)
	}
	if page.state != "" {
		watchState(ctx, page.state, page.id, 10*time.Second, log, run)
	} else {
		ac, err := accessOfEnv()
		if err != nil {
			log.Error("no access to panel", "err", err)
			os.Exit(2)
		}
		run(ctx, ac)
	}
	log.Info("mikan-tg-bot stopped")
}

type addon struct {
	log     *slog.Logger
	kv      *plus.KV
	client  *tgate.Client
	out     *tgate.Outbox
	bot     *tgbot.Bot
	backend *tgbot.Remote
	running sync.WaitGroup
	ready   func(context.Context) error
	extra   []func(ctx context.Context)
}

func newLoopbackTransport() *http.Transport {
	return &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   5 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:        32,
		MaxIdleConnsPerHost: 16,
		IdleConnTimeout:     60 * time.Second,
		DisableCompression:  true,
	}
}

func newAddon(panelURL, panelToken, botURL, botToken string, log *slog.Logger) *addon {
	a := &addon{log: log}
	tr := newLoopbackTransport()
	noRedirect := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	kvClient := &http.Client{Transport: tr, Timeout: 15 * time.Second, CheckRedirect: noRedirect}
	rpcClient := &http.Client{Transport: tr, Timeout: time.Minute, CheckRedirect: noRedirect}
	a.kv = plus.NewKV(panelURL, panelToken, kvClient)
	a.client = tgate.NewClient(botURL, botToken, tr)
	a.out = tgate.NewOutbox(a.client, tgate.DefaultLimits, time.Now, func(int64) {},
		func(err error) { log.Warn("send", "err", err) })
	a.backend = tgbot.NewRemote(panelURL, panelToken, rpcClient)
	a.bot = tgbot.New(tgbot.Deps{
		Backend: a.backend,
		Client:  a.client,
		Outbox:  a.out,
		Go:      a.running.Go,
		Log:     log,
		Now:     time.Now,
		Guard:   guard.New(guard.DefaultConfig(), time.Now),
		KV:      a.kv,
	})
	return a
}

func (a *addon) Run(ctx context.Context) {
	defer a.running.Wait()
	for _, f := range a.extra {
		a.running.Go(func() { f(ctx) })
	}
	a.running.Go(func() { a.out.Run(ctx) })
	a.running.Go(func() { a.setUp(ctx) })
	a.updates(ctx)
}

func (a *addon) setUp(ctx context.Context) {
	backoff := time.Second
	for ctx.Err() == nil {
		if a.ready != nil && a.ready(ctx) != nil {
			sleep(ctx, 3*time.Second)
			continue
		}
		err := a.bot.Started(ctx)
		if err == nil || ctx.Err() != nil {
			return
		}
		a.log.Warn("setup chats", "err", err)
		sleep(ctx, backoff)
		backoff = min(2*backoff, time.Minute)
	}
}

func (a *addon) updates(ctx context.Context) {
	pool := newUpdatePool(a.bot.Update).withLog(a.log)
	pool.Start(ctx)
	defer pool.Stop()

	var offset int64
	backoff := time.Second
	refused := false
	for ctx.Err() == nil {
		if a.ready != nil && a.ready(ctx) != nil {
			sleep(ctx, 3*time.Second)
			continue
		}
		ups, err := a.client.Updates(ctx, offset)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if notHolder(err) {
				if !refused {
					a.log.Info("bot is currently held by another addon; waiting for admin handoff")
				}
				refused = true
				sleep(ctx, min(backoff, 10*time.Second))
				backoff = min(2*backoff, time.Minute)
				continue
			}
			a.log.Warn("updates", "err", err)
			sleep(ctx, backoff)
			backoff = min(2*backoff, time.Minute)
			continue
		}
		if refused {
			a.log.Info("bot is now held by this addon")
			refused = false
			_ = a.bot.Started(ctx)
		}
		backoff = time.Second
		a.bot.AnswerAll(ctx, ups)
		for _, up := range ups {
			offset = up.UpdateID + 1
			if dropBeforePool(up, a.bot.Guard()) {
				continue
			}
			pool.Submit(ctx, up)
		}
	}
}

// dropBeforePool rejects non-private chats and bot senders before they can occupy shared shard queues.
func dropBeforePool(up tgate.Update, g *guard.Guard) bool {
	switch {
	case up.CallbackQuery != nil && up.CallbackQuery.Message != nil:
		q := up.CallbackQuery
		if q.From.IsBot {
			return true
		}
		if q.Message.Chat.ID <= 0 || (q.Message.Chat.Type != "" && q.Message.Chat.Type != "private") {
			if g != nil {
				g.RecordNonPrivate()
			}
			return true
		}
	case up.Message != nil && up.Message.From != nil:
		m := up.Message
		if m.From.IsBot {
			return true
		}
		if m.Chat.ID <= 0 || (m.Chat.Type != "" && m.Chat.Type != "private") {
			if g != nil {
				g.RecordNonPrivate()
			}
			return true
		}
	}
	return false
}

func sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

func notHolder(err error) bool {
	var ae *tgate.APIError
	return errors.As(err, &ae) && ae.Code == 401
}
