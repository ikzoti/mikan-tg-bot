// Package guard provides per-user rate limiting, anti-bruteforce protection for
// subscription linking, and diagnostic counters to protect the bot from flood and abuse.
package guard

import (
	"sync"
	"sync/atomic"
	"time"
)

// Config controls the anti-abuse limits.
type Config struct {
	Enabled               bool    `json:"enabled"`
	MsgRate               float64 `json:"msg_rate"`                // allowed updates/sec per user
	MsgBurst              int     `json:"msg_burst"`               // burst size per user
	LinkMaxAttempts       int     `json:"link_max_attempts"`       // max /start code or URL link tries per window
	LinkWindowMin         int     `json:"link_window_min"`         // sliding window in minutes
	TransferCooldownHours int     `json:"transfer_cooldown_hours"` // cooldown when transfer request is ignored
}

// DefaultConfig returns balanced production anti-abuse limits.
func DefaultConfig() Config {
	return Config{
		Enabled:               true,
		MsgRate:               1.5,
		MsgBurst:              6,
		LinkMaxAttempts:       5,
		LinkWindowMin:         10,
		TransferCooldownHours: 6,
	}
}

// Normalize clamps fields to safe bounds.
func (c *Config) Normalize() {
	if c.MsgRate <= 0 {
		c.MsgRate = 1.5
	}
	if c.MsgRate < 0.1 {
		c.MsgRate = 0.1
	}
	if c.MsgRate > 20 {
		c.MsgRate = 20
	}
	if c.MsgBurst <= 0 {
		c.MsgBurst = 6
	}
	if c.MsgBurst > 50 {
		c.MsgBurst = 50
	}
	if c.LinkMaxAttempts <= 0 {
		c.LinkMaxAttempts = 5
	}
	if c.LinkMaxAttempts > 50 {
		c.LinkMaxAttempts = 50
	}
	if c.LinkWindowMin <= 0 {
		c.LinkWindowMin = 10
	}
	if c.LinkWindowMin > 1440 {
		c.LinkWindowMin = 1440
	}
	if c.TransferCooldownHours <= 0 {
		c.TransferCooldownHours = 6
	}
	if c.TransferCooldownHours > 168 {
		c.TransferCooldownHours = 168
	}
}

// Metrics is a point-in-time snapshot of guard activity for panel diagnostics.
type Metrics struct {
	DroppedNonPrivate int64 `json:"dropped_non_private"`
	RateLimited       int64 `json:"rate_limited"`
	LinkThrottled     int64 `json:"link_throttled"`
	FreshThrottled    int64 `json:"fresh_throttled"`
}

type bucket struct {
	tokens float64
	last   time.Time
}

// Guard enforces per-user anti-flood and anti-bruteforce limits.
type Guard struct {
	now func() time.Time

	mu     sync.Mutex
	cfg    Config
	users  map[int64]*bucket
	links  map[int64][]time.Time
	fresh  map[int64]time.Time
	lastGC time.Time

	droppedNonPrivate atomic.Int64
	rateLimited       atomic.Int64
	linkThrottled     atomic.Int64
	freshThrottled    atomic.Int64
}

// New creates a Guard with the given clock (time.Now if nil).
func New(cfg Config, now func() time.Time) *Guard {
	if now == nil {
		now = time.Now
	}
	cfg.Normalize()
	return &Guard{
		now:    now,
		cfg:    cfg,
		users:  make(map[int64]*bucket),
		links:  make(map[int64][]time.Time),
		fresh:  make(map[int64]time.Time),
		lastGC: now(),
	}
}

// UpdateConfig replaces the active guard settings safely.
func (g *Guard) UpdateConfig(cfg Config) {
	cfg.Normalize()
	g.mu.Lock()
	g.cfg = cfg
	g.mu.Unlock()
}

// Config returns the active guard configuration.
func (g *Guard) Config() Config {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// RecordNonPrivate increments the counter for ignored non-private chats.
func (g *Guard) RecordNonPrivate() {
	g.droppedNonPrivate.Add(1)
}

// IsRateLimited reports whether tgID currently has no interaction tokens available,
// without mutating state or consuming tokens.
func (g *Guard) IsRateLimited(tgID int64) bool {
	if tgID <= 0 {
		return true
	}
	now := g.now()
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.cfg.Enabled {
		return false
	}
	b, ok := g.users[tgID]
	if !ok {
		return false
	}
	tokens := b.tokens
	if dt := now.Sub(b.last).Seconds(); dt > 0 {
		tokens = min(float64(g.cfg.MsgBurst), tokens+dt*g.cfg.MsgRate)
	}
	return tokens < 1
}

// AllowInteraction checks whether tgID may process another message or callback.
func (g *Guard) AllowInteraction(tgID int64) bool {
	if tgID <= 0 {
		return false
	}
	now := g.now()
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.cfg.Enabled {
		return true
	}
	g.maybeGC(now)
	b, ok := g.users[tgID]
	if !ok {
		if len(g.users) >= maxGuardEntries {
			// Hard memory bound under random-ID flood: evict one idle/full bucket in O(1) expected steps.
			g.evictOneUser(now)
		}
		b = &bucket{tokens: float64(g.cfg.MsgBurst), last: now}
		g.users[tgID] = b
	} else {
		if dt := now.Sub(b.last).Seconds(); dt > 0 {
			b.tokens = min(float64(g.cfg.MsgBurst), b.tokens+dt*g.cfg.MsgRate)
			b.last = now
		}
	}
	if b.tokens < 1 {
		g.rateLimited.Add(1)
		return false
	}
	b.tokens--
	return true
}

// AllowLinkAttempt enforces a strict sliding window on subscription linking and code probing.
func (g *Guard) AllowLinkAttempt(tgID int64) bool {
	if tgID <= 0 {
		return false
	}
	now := g.now()
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.cfg.Enabled {
		return true
	}
	g.maybeGC(now)
	win := time.Duration(g.cfg.LinkWindowMin) * time.Minute
	cutoff := now.Add(-win)
	hist := g.links[tgID]
	kept := hist[:0]
	for _, t := range hist {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= g.cfg.LinkMaxAttempts {
		g.links[tgID] = kept
		g.linkThrottled.Add(1)
		return false
	}
	if _, exists := g.links[tgID]; !exists && len(g.links) >= maxGuardEntries {
		g.evictOneLink(cutoff)
	}
	g.links[tgID] = append(kept, now)
	return true
}

const (
	freshCooldown   = 2 * time.Second
	maxGuardEntries = 10000
	gcMinInterval   = 30 * time.Second
)

// AllowFreshButton throttles repeated clicks on broadcast/automation buttons that spawn a new menu.
func (g *Guard) AllowFreshButton(tgID int64) bool {
	if tgID <= 0 {
		return false
	}
	now := g.now()
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.cfg.Enabled {
		return true
	}
	g.maybeGC(now)
	if prev, ok := g.fresh[tgID]; ok && now.Sub(prev) < freshCooldown {
		g.freshThrottled.Add(1)
		return false
	}
	if _, exists := g.fresh[tgID]; !exists && len(g.fresh) >= maxGuardEntries {
		g.evictOneFresh(now)
	}
	g.fresh[tgID] = now
	return true
}

// Snapshot returns current security metrics.
func (g *Guard) Snapshot() Metrics {
	return Metrics{
		DroppedNonPrivate: g.droppedNonPrivate.Load(),
		RateLimited:       g.rateLimited.Load(),
		LinkThrottled:     g.linkThrottled.Load(),
		FreshThrottled:    g.freshThrottled.Load(),
	}
}

func (g *Guard) maybeGC(now time.Time) {
	elapsed := now.Sub(g.lastGC)
	if elapsed < gcMinInterval {
		return
	}
	if len(g.users) < 4000 && len(g.links) < 4000 && len(g.fresh) < 4000 && elapsed < 10*time.Minute {
		return
	}
	g.lastGC = now
	idleCutoff := now.Add(-15 * time.Minute)
	for id, b := range g.users {
		if b.last.Before(idleCutoff) {
			delete(g.users, id)
		}
	}
	linkCutoff := now.Add(-time.Duration(g.cfg.LinkWindowMin) * time.Minute)
	for id, hist := range g.links {
		if len(hist) == 0 || hist[len(hist)-1].Before(linkCutoff) {
			delete(g.links, id)
		}
	}
	freshCutoff := now.Add(-time.Minute)
	for id, t := range g.fresh {
		if t.Before(freshCutoff) {
			delete(g.fresh, id)
		}
	}
}

func (g *Guard) evictOneUser(now time.Time) {
	idleCutoff := now.Add(-time.Minute)
	var victim int64
	var victimRefilled bool
	found := false
	checked := 0
	burst := float64(g.cfg.MsgBurst)
	for id, b := range g.users {
		tokens := b.tokens
		if dt := now.Sub(b.last).Seconds(); dt > 0 {
			tokens = min(burst, tokens+dt*g.cfg.MsgRate)
		}
		refilled := tokens >= burst
		if refilled && b.last.Before(idleCutoff) {
			delete(g.users, id)
			return
		}
		if !found || (refilled && !victimRefilled) || (refilled == victimRefilled && b.last.Before(g.users[victim].last)) {
			victim, victimRefilled, found = id, refilled, true
		}
		checked++
		if checked >= 32 {
			break
		}
	}
	if found {
		delete(g.users, victim)
	}
}

func (g *Guard) evictOneLink(cutoff time.Time) {
	var victim int64
	var oldest time.Time
	var victimThrottled bool
	checked := 0
	for id, hist := range g.links {
		if len(hist) == 0 || hist[len(hist)-1].Before(cutoff) {
			delete(g.links, id)
			return
		}
		last := hist[len(hist)-1]
		throttled := len(hist) >= g.cfg.LinkMaxAttempts
		// Prefer evicting non-throttled users before resetting active brute-force limits.
		if victim == 0 || (!throttled && victimThrottled) || (throttled == victimThrottled && last.Before(oldest)) {
			victim, oldest, victimThrottled = id, last, throttled
		}
		checked++
		if checked >= 32 {
			break
		}
	}
	if victim != 0 {
		delete(g.links, victim)
	}
}

func (g *Guard) evictOneFresh(now time.Time) {
	cutoff := now.Add(-freshCooldown)
	var victim int64
	var oldest time.Time
	checked := 0
	for id, t := range g.fresh {
		if t.Before(cutoff) {
			delete(g.fresh, id)
			return
		}
		if oldest.IsZero() || t.Before(oldest) {
			victim, oldest = id, t
		}
		checked++
		if checked >= 32 {
			break
		}
	}
	if victim != 0 {
		delete(g.fresh, victim)
	}
}
