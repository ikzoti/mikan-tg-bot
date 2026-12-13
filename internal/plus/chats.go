package plus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	chatsPrefix = "chats/"
	chatShards  = 256
	flushEvery  = 10 * time.Second
	maxChatName = 32
)

type Chat struct {
	First   int64            `json:"f,omitempty"`
	Seen    int64            `json:"l,omitempty"`
	Start   bool             `json:"st,omitempty"`
	Blocked int64            `json:"b,omitempty"`
	Name    string           `json:"n,omitempty"`
	Sent    map[string]int64 `json:"s,omitempty"`
	Due     []Due            `json:"d,omitempty"`
}

type Due struct {
	Rule   string `json:"r"`
	At     int64  `json:"t"`
	OrigAt int64  `json:"o,omitempty"`
	Tries  int    `json:"n,omitempty"`
	User   int64  `json:"u,omitempty"`
	Event  int64  `json:"e,omitempty"`
}

type DueItem struct {
	TgID int64
	Due
}

type chatShard struct {
	ver   int64
	chats map[int64]*Chat
}

type Chats struct {
	kv  *KV
	log *slog.Logger
	now func() time.Time

	flushMu sync.Mutex // serializes Flush() to prevent self-inflicted KV conflicts
	mu      sync.Mutex
	shards  [chatShards]chatShard
	dirty   map[int]bool
	loaded  bool
	full    map[int]bool
}

func NewChats(kv *KV, log *slog.Logger, now func() time.Time) *Chats {
	c := &Chats{kv: kv, log: log, now: now, dirty: map[int]bool{}, full: map[int]bool{}}
	for i := range c.shards {
		c.shards[i].chats = map[int64]*Chat{}
	}
	return c
}

func shardOf(tg int64) int {
	v := tg % chatShards
	if v < 0 {
		v = -v
	}
	return int(v)
}

func shardKey(i int) string { return fmt.Sprintf("%s%02x", chatsPrefix, i) }

func (c *Chats) chat(tg int64, create bool) *Chat {
	s := &c.shards[shardOf(tg)]
	ch := s.chats[tg]
	if ch == nil && create {
		ch = &Chat{}
		s.chats[tg] = ch
	}
	return ch
}

func (c *Chats) touch(tg int64) { c.dirty[shardOf(tg)] = true }

func (c *Chats) Loaded() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.loaded
}

func (c *Chats) Seen(tg int64, name string, start bool) bool {
	if tg <= 0 {
		return false
	}
	now := c.now().Unix()
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := c.chat(tg, false)
	isNew := ch == nil
	if isNew {
		ch = c.chat(tg, true)
		ch.First, ch.Start = now, start
	} else if ch.First == 0 {
		ch.First = now
	}
	if isNew || ch.Blocked != 0 || now-ch.Seen >= 24*3600 {
		ch.Seen = now
		ch.Blocked = 0
		c.touch(tg)
	}
	if name = cut(name, maxChatName); name != "" && name != ch.Name {
		ch.Name = name
		c.touch(tg)
	}
	return isNew
}

func (c *Chats) Blocked(tg int64) {
	if tg <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := c.chat(tg, true)
	if ch.Blocked == 0 {
		ch.Blocked = c.now().Unix()
		c.touch(tg)
	}
}

func (c *Chats) Seed(tgs []int64) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, tg := range tgs {
		if tg > 0 && c.chat(tg, false) == nil {
			c.chat(tg, true)
			c.touch(tg)
			n++
		}
	}
	return n
}

func (c *Chats) Get(tg int64) (Chat, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := c.chat(tg, false)
	if ch == nil {
		return Chat{}, false
	}
	return ch.copy(), true
}

func (ch *Chat) copy() Chat {
	out := *ch
	if ch.Sent != nil {
		out.Sent = make(map[string]int64, len(ch.Sent))
		for k, v := range ch.Sent {
			out.Sent[k] = v
		}
	}
	out.Due = slices.Clone(ch.Due)
	return out
}

func (c *Chats) Each(f func(tg int64, ch Chat)) {
	type item struct {
		tg int64
		ch Chat
	}
	c.mu.Lock()
	total := 0
	for i := range c.shards {
		total += len(c.shards[i].chats)
	}
	all := make([]item, 0, total)
	for i := range c.shards {
		for tg, ch := range c.shards[i].chats {
			all = append(all, item{tg, ch.copy()})
		}
	}
	c.mu.Unlock()
	slices.SortFunc(all, func(a, b item) int {
		switch {
		case a.tg < b.tg:
			return -1
		case a.tg > b.tg:
			return 1
		}
		return 0
	})
	for _, it := range all {
		f(it.tg, it.ch)
	}
}

// EachLight visits every chat under the lock without deep-cloning Sent/Due or sorting.
// Callers MUST NOT mutate the passed Chat or call other Chats methods inside f.
func (c *Chats) EachLight(f func(tg int64, ch *Chat)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := range c.shards {
		for tg, ch := range c.shards[i].chats {
			f(tg, ch)
		}
	}
}

func (c *Chats) Counts() (total, blocked int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := range c.shards {
		for _, ch := range c.shards[i].chats {
			total++
			if ch.Blocked != 0 {
				blocked++
			}
		}
	}
	return total, blocked
}

func (c *Chats) Sent(tg int64, rule string) int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ch := c.chat(tg, false); ch != nil {
		return ch.Sent[rule]
	}
	return 0
}

func (c *Chats) MarkSent(tg int64, rule string, v int64) {
	if tg <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := c.chat(tg, true)
	if ch.Sent == nil {
		ch.Sent = map[string]int64{}
	}
	ch.Sent[rule] = v
	c.touch(tg)
}

// Forget removes marks for deleted rules and stale subscription-term marks older than maxAge.
func (c *Chats) Forget(keep func(rule string) bool, maxTermAge time.Duration) {
	cutoff := int64(0)
	if maxTermAge > 0 {
		cutoff = c.now().Add(-maxTermAge).Unix()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := range c.shards {
		for _, ch := range c.shards[i].chats {
			for r, val := range ch.Sent {
				drop := !keep(r)
				if !drop && cutoff > 0 && strings.Contains(r, ":") && val > 0 && val < cutoff {
					drop = true
				}
				if drop {
					delete(ch.Sent, r)
					c.dirty[i] = true
				}
			}
			kept := ch.Due[:0]
			for _, d := range ch.Due {
				if keep(d.Rule) {
					kept = append(kept, d)
				}
			}
			if len(kept) != len(ch.Due) {
				ch.Due = kept
				c.dirty[i] = true
			}
		}
	}
}

func (c *Chats) AddDue(tg int64, d Due) {
	if tg <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := c.chat(tg, true)
	ch.Due = slices.DeleteFunc(ch.Due, func(x Due) bool { return x.Rule == d.Rule && x.User == d.User })
	ch.Due = append(ch.Due, d)
	c.touch(tg)
}

func (c *Chats) TakeDue(now time.Time) []DueItem {
	t := now.Unix()
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []DueItem
	for i := range c.shards {
		for tg, ch := range c.shards[i].chats {
			if len(ch.Due) == 0 {
				continue
			}
			kept := ch.Due[:0]
			for _, d := range ch.Due {
				if d.At <= t {
					out = append(out, DueItem{TgID: tg, Due: d})
				} else {
					kept = append(kept, d)
				}
			}
			if len(kept) != len(ch.Due) {
				ch.Due = kept
				c.dirty[i] = true
			}
		}
	}
	slices.SortFunc(out, func(a, b DueItem) int {
		switch {
		case a.At < b.At:
			return -1
		case a.At > b.At:
			return 1
		default:
			return 0
		}
	})
	return out
}

func (c *Chats) Load(ctx context.Context) error {
	keys, err := c.kv.Keys(ctx, chatsPrefix)
	if err != nil {
		return err
	}
	type got struct {
		i     int
		ver   int64
		chats map[int64]*Chat
	}
	var all []got
	for _, k := range keys {
		i, ok := shardIndex(k)
		if !ok {
			continue
		}
		b, ver, err := c.kv.Get(ctx, k)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		chats, err := decodeShard(b)
		if err != nil {
			c.log.Warn("chats: corrupt shard reset", "key", k, "err", err)
			chats = map[int64]*Chat{}
		}
		all = append(all, got{i, ver, chats})
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, g := range all {
		s := &c.shards[g.i]
		s.ver = g.ver
		local := s.chats
		s.chats = g.chats
		for tg, ch := range local {
			s.chats[tg] = merge(s.chats[tg], ch)
			c.dirty[g.i] = true
		}
	}
	c.loaded = true
	return nil
}

func shardIndex(key string) (int, bool) {
	h, ok := strings.CutPrefix(key, chatsPrefix)
	if !ok {
		return 0, false
	}
	i, err := strconv.ParseUint(h, 16, 16)
	if err != nil || i >= chatShards {
		return 0, false
	}
	return int(i), true
}

func decodeShard(b []byte) (map[int64]*Chat, error) {
	var raw map[string]*Chat
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, err
	}
	out := make(map[int64]*Chat, len(raw))
	for k, v := range raw {
		tg, err := strconv.ParseInt(k, 10, 64)
		if err != nil || v == nil {
			continue
		}
		out[tg] = v
	}
	return out, nil
}

func merge(stored, local *Chat) *Chat {
	if stored == nil {
		return local
	}
	out := stored.copy()
	if local.First != 0 && (out.First == 0 || local.First < out.First) {
		out.First = local.First
	}
	out.Start = out.Start || local.Start
	if local.Seen > out.Seen {
		out.Seen, out.Blocked = local.Seen, local.Blocked
	}
	if local.Blocked > out.Seen {
		out.Blocked = local.Blocked
	}
	if local.Name != "" {
		out.Name = local.Name
	}
	for k, v := range local.Sent {
		if out.Sent == nil {
			out.Sent = map[string]int64{}
		}
		out.Sent[k] = max(out.Sent[k], v)
	}
	for _, d := range local.Due {
		if !slices.Contains(out.Due, d) {
			out.Due = append(out.Due, d)
		}
	}
	return &out
}

func (c *Chats) Run(ctx context.Context) {
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	for wait := time.Second; ctx.Err() == nil; wait = min(2*wait, time.Minute) {
		err := c.Load(ctx)
		if err == nil {
			break
		}
		if ctx.Err() == nil {
			c.log.Warn("chats: read", "err", err)
		}
		timer.Reset(wait)
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
	t := time.NewTicker(flushEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			fctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			c.Flush(fctx)
			cancel()
			return
		case <-t.C:
			c.Flush(ctx)
		}
	}
}

func (c *Chats) Flush(ctx context.Context) {
	c.flushMu.Lock()
	defer c.flushMu.Unlock()

	type snap struct {
		i     int
		ver   int64
		chats map[int64]Chat
	}
	c.mu.Lock()
	if !c.loaded {
		c.mu.Unlock()
		return
	}
	snaps := make([]snap, 0, len(c.dirty))
	for i := range c.dirty {
		s := &c.shards[i]
		cp := make(map[int64]Chat, len(s.chats))
		for tg, ch := range s.chats {
			cp[tg] = ch.copy()
		}
		snaps = append(snaps, snap{i: i, ver: s.ver, chats: cp})
		delete(c.dirty, i)
	}
	c.mu.Unlock()

	// Marshal JSON outside c.mu so incoming Telegram updates never stall during flush.
	type job struct {
		i    int
		ver  int64
		body []byte
	}
	jobs := make([]job, 0, len(snaps))
	for _, sn := range snaps {
		raw := make(map[string]*Chat, len(sn.chats))
		for tg := range sn.chats {
			ch := sn.chats[tg]
			raw[strconv.FormatInt(tg, 10)] = &ch
		}
		b, err := json.Marshal(raw)
		if err != nil {
			continue
		}
		jobs = append(jobs, job{sn.i, sn.ver, b})
	}

	for _, j := range jobs {
		ver := j.ver
		if ver == 0 {
			ver = -1
		}
		nv, err := c.kv.Put(ctx, shardKey(j.i), j.body, ver, 0)
		c.mu.Lock()
		switch {
		case err == nil:
			c.shards[j.i].ver = nv
			delete(c.full, j.i)
		case errors.Is(err, ErrConflict):
			c.mu.Unlock()
			c.reread(ctx, j.i)
			c.mu.Lock()
			c.dirty[j.i] = true
		default:
			if strings.Contains(err.Error(), "HTTP 413") || strings.Contains(err.Error(), "HTTP 400") {
				// Do not re-mark dirty on permanent 413 until next mutation to avoid eternal 10s retry storms.
				if !c.full[j.i] {
					c.full[j.i] = true
					c.log.Error("chats: shard exceeds panel 64 KiB limit", "key", shardKey(j.i), "bytes", len(j.body))
				}
			} else {
				c.dirty[j.i] = true
				if ctx.Err() == nil {
					c.log.Warn("chats: write", "key", shardKey(j.i), "err", err)
				}
			}
		}
		c.mu.Unlock()
	}
}

func (c *Chats) reread(ctx context.Context, i int) {
	b, ver, err := c.kv.Get(ctx, shardKey(i))
	if err != nil && !errors.Is(err, ErrNotFound) {
		return
	}
	stored := map[int64]*Chat{}
	if err == nil {
		if m, err := decodeShard(b); err == nil {
			stored = m
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	s := &c.shards[i]
	for tg, ch := range s.chats {
		stored[tg] = merge(stored[tg], ch)
	}
	s.chats, s.ver = stored, ver
}

func cut(s string, n int) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < 0x20 {
			return -1
		}
		return r
	}, s))
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}
