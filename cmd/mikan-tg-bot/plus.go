package main

import (
	"cmp"
	"context"
	"errors"
	"os"
	"sync"
	"time"

	addonpage "mikanbot/internal/addon"
	"mikanbot/internal/events"
	"mikanbot/internal/integration"
	"mikanbot/internal/plus"
	"mikanbot/internal/tgbot"
)

type pageConf struct {
	state  string
	id     string
	listen string
	token  string
}

func pageOfEnv() pageConf {
	p := pageConf{state: os.Getenv("BOT_ADDON_STATE"), id: cmp.Or(os.Getenv("BOT_ADDON_ID"), addonID)}
	if p.state != "" {
		p.listen = cmp.Or(os.Getenv("BOT_LISTEN"), "127.0.0.1:18495")
		return p
	}
	p.listen, p.token = os.Getenv("MIKAN_ADAPTER_LISTEN"), os.Getenv("MIKAN_ADAPTER_TOKEN")
	if p.token == "" {
		p.listen = ""
	}
	return p
}

func (a *addon) plus(ac access, page pageConf, sock string) {
	kv := a.kv
	set := plus.NewStore(kv, a.log)
	a.bot.Plus(set, a.log)
	ex := tgbot.Extras{
		Menu:       plus.NewMenu(kv, a.log),
		Auto:       plus.NewAuto(kv, a.log, time.Now),
		Chats:      plus.NewChats(kv, a.log, time.Now),
		Broadcasts: plus.NewBroadcasts(kv),
		Stats:      plus.NewStats(kv, a.log, time.Now),
	}
	conn := integration.New(kv, sock)
	client := conn.Client()
	a.backend.UseSDK(client)
	var (
		readyMu sync.Mutex
		readyAt time.Time
	)
	a.ready = func(ctx context.Context) error {
		readyMu.Lock()
		if !readyAt.IsZero() && time.Since(readyAt) < 3*time.Second {
			readyMu.Unlock()
			return nil
		}
		readyMu.Unlock()
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		_, err := a.backend.ReadConfig(rctx)
		if err == nil {
			readyMu.Lock()
			readyAt = time.Now()
			readyMu.Unlock()
		}
		return err
	}
	ex.Users = plus.NewSDKUsers(client, a.log, func(ctx context.Context, tg int64) ([]int64, error) {
		account, err := a.backend.Context(ctx, tg)
		var ids []int64
		for _, u := range account.Links {
			ids = append(ids, u.ID)
		}
		return ids, err
	})
	a.bot.PlusExtras(ex)
	hooks := integration.NewInbox(kv, conn)
	a.extra = append(a.extra, func(ctx context.Context) {
		// Wait for Auto and Chats to finish initial KV load before draining queued webhooks,
		// so slow startup never burns per-event retry attempts into DLQ.
		for ctx.Err() == nil && (!ex.Auto.Loaded() || !ex.Chats.Loaded()) {
			sleep(ctx, 500*time.Millisecond)
		}
		if ctx.Err() != nil {
			return
		}
		whenReady := func(f func(context.Context, events.Event) error) func(context.Context, events.Event) error {
			return func(ctx context.Context, e events.Event) error {
				if !ex.Auto.Loaded() || !ex.Chats.Loaded() {
					return errors.New("загрузка настроек")
				}
				if !a.bot.Holds(ctx) {
					return nil
				}
				if err := a.ready(ctx); err != nil {
					return err
				}
				return f(ctx, e)
			}
		}
		hooks.Run(ctx, a.log, whenReady(a.bot.WebhookMessage), whenReady(a.bot.HandleEvent))
	})
	a.extra = append(a.extra, set.Run, ex.Menu.Run, ex.Auto.Run, ex.Chats.Run, ex.Stats.Run, a.bot.AutoRun, a.bot.BroadcastRun,
		func(ctx context.Context) {
			ex.Users.Run(ctx, 10*time.Minute, func(byTg map[int64][]plus.Sub) {
				if !ex.Chats.Loaded() {
					return
				}
				tgs := make([]int64, 0, len(byTg))
				for tg := range byTg {
					tgs = append(tgs, tg)
				}
				if n := ex.Chats.Seed(tgs); n > 0 {
					a.log.Info("chats seeded from panel subscribers", "n", n)
				}
			})
		})
	if page.listen == "" {
		return
	}
	d := addonpage.Deps{
		Connection:      conn,
		Webhook:         hooks,
		WebhookDiag:     hooks,
		ID:              page.id,
		State:           page.state,
		Token:           page.token,
		Version:         version,
		Set:             set,
		Log:             a.log,
		Refused:         a.bot.LastRefused,
		MediaError:      a.bot.LastMediaError,
		ClearMediaError: a.bot.ClearMediaError,
		Texts:           tgbot.TextEntries,
		Saved:           func(ctx context.Context) { _ = a.bot.Started(ctx) },
		Menu:            ex.Menu,
		Auto:            ex.Auto,
		Chats:           ex.Chats,
		Users:           ex.Users,
		Bot:             a.bot,
		Jobs:            ex.Broadcasts,
		Vars:            tgbot.Vars,
		Stats:           ex.Stats,
		BuiltinDefaults: a.bot.BuiltinDefaults,
		PanelNotify:     a.bot.PanelNotify,
		Brand:           a.backend.Brand,
		GuardMetrics:    a.bot.Guard().Snapshot,
	}
	a.extra = append(a.extra, func(ctx context.Context) {
		if err := addonpage.Serve(ctx, page.listen, d); err != nil {
			a.log.Error("settings page server failed", "listen", page.listen, "err", err)
		}
	})
}
