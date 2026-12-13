package tgbot

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"mikanbot/internal/plus"
	"mikanbot/internal/tgate"
)

var (
	ErrBroadcastBusy  = errors.New("broadcast_busy")
	ErrBroadcastNone  = errors.New("broadcast_none")
	ErrBroadcastUsers = errors.New("broadcast_users")
	ErrBroadcastEmpty = errors.New("broadcast_empty")
	ErrNotHolder      = errors.New("not_holder")
)

const (
	holderTTL    = 20 * time.Second
	bulkInFlight = 32 // smaller in-flight window + Outbox.PurgeBulk makes cancellation immediate
)

func (b *Bot) Holds(ctx context.Context) bool {
	if b.x == nil {
		return true
	}
	r := b.bc()
	r.mu.Lock()
	if !r.holdAt.IsZero() && time.Since(r.holdAt) < holderTTL {
		h := r.holds
		r.mu.Unlock()
		return h
	}
	prevHolds, hasPrev := r.holds, !r.holdAt.IsZero()
	r.mu.Unlock()
	_, err := b.d.Client.Me(ctx)
	var ae *tgate.APIError
	h := !(errors.As(err, &ae) && ae.Code == 401)
	if err != nil && h {
		if hasPrev {
			return prevHolds
		}
		return true
	}
	r.mu.Lock()
	r.holds, r.holdAt = h, time.Now()
	r.mu.Unlock()
	return h
}

func notHolderErr(err error) bool {
	var ae *tgate.APIError
	return errors.As(err, &ae) && ae.Code == 401
}

type bcast struct {
	once   sync.Once
	mu     sync.Mutex
	wake   chan struct{}
	cancel atomic.Bool
	holds  bool
	holdAt time.Time
}

func (b *Bot) bc() *bcast {
	r := &b.x.bc
	r.once.Do(func() { r.wake = make(chan struct{}, 1) })
	return r
}

func (r *bcast) poke() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

func matchesTariffs(subs []plus.Sub, tariffs []string, onlyActive bool) bool {
	if len(tariffs) == 0 {
		return true
	}
	for _, s := range subs {
		if onlyActive && !s.Works() {
			continue
		}
		if slices.Contains(tariffs, s.TariffName) {
			return true
		}
	}
	return false
}

// AudienceFiltered returns recipients matching both audience key and optional tariff filter.
func (b *Bot) AudienceFiltered(key string, tariffs []string) ([]int64, error) {
	if b.x == nil || b.x.e.Chats == nil {
		return nil, ErrBroadcastNone
	}
	e := b.x.e
	aud, ok := plus.AudienceOf(key)
	if !ok {
		return nil, ErrBroadcastNone
	}
	var byTg map[int64][]plus.Sub
	usersOK := false
	if e.Users != nil {
		var at time.Time
		var err error
		byTg, at, err = e.Users.Snapshot()
		usersOK = err == nil && !at.IsZero()
	}
	if (aud.Users || len(tariffs) > 0) && !usersOK {
		return nil, ErrBroadcastUsers
	}
	seen := map[int64]bool{}
	var out []int64
	add := func(tg int64) {
		if seen[tg] {
			return
		}
		seen[tg] = true
		subs := byTg[tg]
		switch key {
		case "active":
			if !plus.Has(subs) || !matchesTariffs(subs, tariffs, true) {
				return
			}
		case "expired":
			if len(subs) == 0 || plus.Has(subs) || !matchesTariffs(subs, tariffs, false) {
				return
			}
		case "none":
			if len(subs) > 0 {
				return
			}
		case "all":
			if len(tariffs) > 0 && !matchesTariffs(subs, tariffs, false) {
				return
			}
		}
		out = append(out, tg)
	}
	blocked := map[int64]bool{}
	e.Chats.EachLight(func(tg int64, ch *plus.Chat) {
		if ch.Blocked != 0 {
			blocked[tg] = true
			return
		}
		add(tg)
	})
	for tg := range byTg {
		if !blocked[tg] {
			add(tg)
		}
	}
	slices.Sort(out)
	return out, nil
}

func (b *Bot) Audience(key string) ([]int64, error) {
	return b.AudienceFiltered(key, nil)
}

func (b *Bot) AudienceCounts() (map[string]int, bool) {
	if b.x == nil || b.x.e.Chats == nil {
		return map[string]int{}, false
	}
	e := b.x.e
	var byTg map[int64][]plus.Sub
	usersOK := false
	if e.Users != nil {
		var at time.Time
		var err error
		byTg, at, err = e.Users.Snapshot()
		usersOK = err == nil && !at.IsZero()
	}
	// Single-pass count over all chats + subscribers without deep-cloning or sorting.
	seen := map[int64]bool{}
	blocked := map[int64]bool{}
	var nAll, nActive, nExpired, nNone int
	count := func(tg int64) {
		if seen[tg] {
			return
		}
		seen[tg] = true
		nAll++
		if !usersOK {
			return
		}
		subs := byTg[tg]
		switch {
		case len(subs) == 0:
			nNone++
		case plus.Has(subs):
			nActive++
		default:
			nExpired++
		}
	}
	e.Chats.EachLight(func(tg int64, ch *plus.Chat) {
		if ch.Blocked != 0 {
			blocked[tg] = true
			return
		}
		count(tg)
	})
	for tg := range byTg {
		if !blocked[tg] {
			count(tg)
		}
	}
	out := map[string]int{"all": nAll}
	if usersOK {
		out["active"] = nActive
		out["expired"] = nExpired
		out["none"] = nNone
	}
	return out, usersOK
}

// AudienceEstimate computes the exact recipient count for a specific audience + tariff filter.
func (b *Bot) AudienceEstimate(key string, tariffs []string) (int, error) {
	to, err := b.AudienceFiltered(key, tariffs)
	if err != nil {
		return 0, err
	}
	return len(to), nil
}

func (b *Bot) StartBroadcast(ctx context.Context, j plus.Broadcast) (*plus.Broadcast, error) {
	if b.x == nil || b.x.e.Broadcasts == nil || b.x.e.Chats == nil {
		return nil, ErrBroadcastNone
	}
	if err := j.Valid(); err != nil {
		return nil, err
	}
	if !b.Holds(ctx) {
		return nil, ErrNotHolder
	}
	r := b.bc()
	r.mu.Lock()
	defer r.mu.Unlock()
	st := b.x.e.Broadcasts
	cur, err := st.Job(ctx)
	if err != nil {
		return nil, err
	}
	if cur.Active() {
		return nil, ErrBroadcastBusy
	}
	now := b.d.Now()
	j.ID, j.Created = plus.NewID(now.UnixNano()/1e6), now.Unix()
	j.Sent, j.Failed, j.Blocked, j.Next, j.Total, j.Chunks, j.Started, j.Finished, j.Error = 0, 0, 0, 0, 0, 0, 0, 0, ""
	if j.At > now.Unix()+30 {
		if _, err := b.AudienceFiltered(j.Audience, j.Tariffs); err != nil {
			return nil, err
		}
		j.State = plus.BcastScheduled
	} else {
		j.At = 0
		if err := b.begin(ctx, &j); err != nil {
			return nil, err
		}
	}
	if err := st.Save(ctx, &j); err != nil {
		return nil, err
	}
	r.cancel.Store(false)
	r.poke()
	b.d.Log.Info("broadcast started", "id", j.ID, "audience", j.Audience, "tariffs", j.Tariffs, "state", j.State, "total", j.Total)
	return &j, nil
}

func (b *Bot) begin(ctx context.Context, j *plus.Broadcast) error {
	to, err := b.AudienceFiltered(j.Audience, j.Tariffs)
	if err != nil {
		return err
	}
	if len(to) == 0 {
		return ErrBroadcastEmpty
	}
	if err := b.x.e.Broadcasts.SetRecipients(ctx, j, to); err != nil {
		return err
	}
	j.State, j.Started = plus.BcastRunning, b.d.Now().Unix()
	return nil
}

// CancelBroadcast immediately halts a running or scheduled broadcast and purges queued bulk sends.
func (b *Bot) CancelBroadcast(ctx context.Context) (*plus.Broadcast, error) {
	if b.x == nil || b.x.e.Broadcasts == nil {
		return nil, ErrBroadcastNone
	}
	r := b.bc()
	r.mu.Lock()
	defer r.mu.Unlock()
	st := b.x.e.Broadcasts
	j, err := st.Job(ctx)
	if err != nil {
		return nil, err
	}
	if !j.Active() {
		return j, nil
	}
	r.cancel.Store(true)
	if b.d.Outbox != nil {
		b.d.Outbox.PurgeBulk()
	}
	if j.State == plus.BcastScheduled {
		j.State, j.Finished = plus.BcastCancelled, b.d.Now().Unix()
		return j, st.Done(ctx, j)
	}
	r.poke()
	return j, nil
}

func (b *Bot) BroadcastRun(ctx context.Context) {
	if b.x == nil || b.x.e.Broadcasts == nil || b.x.e.Chats == nil {
		return
	}
	r := b.bc()
	cleaned := false
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for {
		wait := 2 * time.Minute
		active, err := b.bcastStep(ctx, &cleaned)
		if err != nil && ctx.Err() == nil {
			b.x.auto.warn(b.d.Log, "broadcast step", "err", err)
			wait = 15 * time.Second
		} else if active {
			wait = 5 * time.Second
		} else if !b.x.e.Chats.Loaded() {
			wait = 3 * time.Second
		}
		timer.Reset(wait)
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-r.wake:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		}
	}
}

func (b *Bot) bcastStep(ctx context.Context, cleaned *bool) (bool, error) {
	if !b.x.e.Chats.Loaded() {
		return false, nil
	}
	st := b.x.e.Broadcasts
	r := b.bc()
	r.mu.Lock()
	j, err := st.Job(ctx)
	if err != nil {
		r.mu.Unlock()
		return false, err
	}
	if !*cleaned {
		*cleaned = true
		keepID := ""
		if j.Active() {
			keepID = j.ID
		}
		go func(id string) {
			cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			st.Leftovers(cctx, id)
		}(keepID)
	}
	if !j.Active() {
		r.mu.Unlock()
		return false, nil
	}
	if j.State == plus.BcastScheduled {
		if b.d.Now().Unix() < j.At {
			r.mu.Unlock()
			return true, nil
		}
		if err := b.begin(ctx, j); err != nil {
			if errors.Is(err, ErrBroadcastEmpty) {
				j.State, j.Finished, j.Error = plus.BcastCancelled, b.d.Now().Unix(), err.Error()
				doneErr := st.Done(ctx, j)
				r.mu.Unlock()
				return false, doneErr
			}
			// Transient error (e.g. users snapshot still loading / KV hiccup): retry on next step.
			r.mu.Unlock()
			return true, err
		}
		if err := st.Save(ctx, j); err != nil {
			r.mu.Unlock()
			return true, err
		}
	}
	r.mu.Unlock()
	return true, b.sendJob(ctx, j)
}

type progress struct {
	mu    sync.Mutex
	next  int
	ahead map[int]bool
}

func newProgress(j *plus.Broadcast) *progress {
	p := &progress{next: j.Next, ahead: map[int]bool{}}
	done := j.Sent + j.Failed + j.Blocked
	if len(j.Ahead) == 0 && p.next > done {
		p.next = done
	}
	for _, i := range j.Ahead {
		if i >= p.next {
			p.ahead[i] = true
		}
	}
	return p
}

func (p *progress) done(i int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if i < p.next {
		return
	}
	p.ahead[i] = true
	for p.ahead[p.next] {
		delete(p.ahead, p.next)
		p.next++
	}
}

func (p *progress) isDone(i int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return i < p.next || p.ahead[i]
}

func (p *progress) put(j *plus.Broadcast) {
	p.mu.Lock()
	defer p.mu.Unlock()
	j.Next = p.next
	j.Ahead = j.Ahead[:0]
	for i := range p.ahead {
		j.Ahead = append(j.Ahead, i)
	}
	slices.Sort(j.Ahead)
}

func (b *Bot) sendJob(ctx context.Context, j *plus.Broadcast) error {
	st := b.x.e.Broadcasts
	r := b.bc()
	// Handle cancellation even if the bot is currently paused due to !Holds.
	if r.cancel.Load() {
		r.mu.Lock()
		defer r.mu.Unlock()
		j.State, j.Finished = plus.BcastCancelled, b.d.Now().Unix()
		j.Ahead = nil
		return st.Done(ctx, j)
	}
	if !b.Holds(ctx) {
		return nil
	}
	pm := b.prepareMsg(ctx, j.Message, "b."+j.ID)
	w := wordsFor(b.config(ctx).Lang)
	var byTg map[int64][]plus.Sub
	if b.x.e.Users != nil {
		byTg, _, _ = b.x.e.Users.Snapshot()
	}
	prog := newProgress(j)
	var sent, failed, blocked, inFlight atomic.Int64
	var lost atomic.Bool
	sent.Store(int64(j.Sent))
	failed.Store(int64(j.Failed))
	blocked.Store(int64(j.Blocked))
	doneOf := func(idx int) func(error) {
		return func(err error) {
			var ae *tgate.APIError
			switch {
			case err == nil:
				sent.Add(1)
			case errors.Is(err, context.Canceled):
				// Purged by instant cancellation: do not count as failed or done.
				inFlight.Add(-1)
				return
			case notHolderErr(err):
				lost.Store(true)
				inFlight.Add(-1)
				return
			case errors.As(err, &ae) && ae.Code == 403:
				blocked.Add(1)
			default:
				failed.Add(1)
			}
			prog.done(idx)
			inFlight.Add(-1)
		}
	}
	save := func() {
		j.Sent, j.Failed, j.Blocked = int(sent.Load()), int(failed.Load()), int(blocked.Load())
		prog.put(j)
		sctx := ctx
		var cancel context.CancelFunc
		if sctx.Err() != nil {
			sctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
		}
		_ = st.Save(sctx, j)
	}
	lastSave := time.Now()
	stop := func() bool { return ctx.Err() != nil || r.cancel.Load() || lost.Load() }

	pollTimer := time.NewTimer(100 * time.Millisecond)
	defer pollTimer.Stop()

	var fetchErr error
	for n := prog.next / plus.BcastChunk; n < j.Chunks && !stop(); n++ {
		to, err := st.Recipients(ctx, j, n)
		if err != nil {
			fetchErr = err
			break
		}
		for i, tg := range to {
			idx := n*plus.BcastChunk + i
			if prog.isDone(idx) {
				continue
			}
			for inFlight.Load() >= bulkInFlight && !stop() {
				pollTimer.Reset(100 * time.Millisecond)
				select {
				case <-ctx.Done():
				case <-pollTimer.C:
				}
				if time.Since(lastSave) > 2*time.Second {
					save()
					lastSave = time.Now()
				}
			}
			if stop() {
				break
			}
			sub := pickSubFor(byTg[tg], j.Audience, j.Tariffs)
			inFlight.Add(1)
			delivery := pm
			if sub != nil {
				delivery.subject = sub.ID
			}
			b.queueAdmin(tg, delivery, b.msgVars(w, pm.brand, tg, sub), sub != nil, "bulk", doneOf(idx))
		}
	}
	if r.cancel.Load() && b.d.Outbox != nil {
		b.d.Outbox.PurgeBulk()
	}
	for inFlight.Load() > 0 && ctx.Err() == nil {
		pollTimer.Reset(100 * time.Millisecond)
		select {
		case <-b.d.Outbox.Stopped():
			save()
			return nil
		case <-ctx.Done():
		case <-pollTimer.C:
		}
		if time.Since(lastSave) > 2*time.Second {
			save()
			lastSave = time.Now()
		}
	}
	if ctx.Err() != nil {
		save()
		return nil
	}
	if fetchErr != nil && !r.cancel.Load() {
		save()
		return fetchErr
	}
	if lost.Load() && !r.cancel.Load() {
		save()
		r.mu.Lock()
		r.holdAt = time.Time{}
		r.mu.Unlock()
		b.d.Log.Warn("broadcast paused: bot held by another addon", "id", j.ID, "done", j.Sent+j.Failed+j.Blocked, "total", j.Total)
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	save()
	j.State, j.Finished = plus.BcastDone, b.d.Now().Unix()
	if r.cancel.Load() {
		j.State = plus.BcastCancelled
	}
	j.Ahead = nil
	b.d.Log.Info("broadcast finished", "id", j.ID, "state", j.State, "sent", j.Sent, "failed", j.Failed, "blocked", j.Blocked)
	return st.Done(ctx, j)
}

func pickSub(subs []plus.Sub) *plus.Sub {
	for i := range subs {
		if subs[i].Works() {
			return &subs[i]
		}
	}
	if len(subs) > 0 {
		return &subs[0]
	}
	return nil
}

// pickSubFor prefers a subscription matching the broadcast's audience and tariff filter.
func pickSubFor(subs []plus.Sub, audience string, tariffs []string) *plus.Sub {
	if len(tariffs) > 0 {
		for i := range subs {
			if audience == "active" && !subs[i].Works() {
				continue
			}
			if audience == "expired" && subs[i].Works() {
				continue
			}
			if slices.Contains(tariffs, subs[i].TariffName) {
				return &subs[i]
			}
		}
	}
	if audience == "expired" {
		for i := range subs {
			if !subs[i].Works() {
				return &subs[i]
			}
		}
	}
	return pickSub(subs)
}
