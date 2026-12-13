package plus

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"strings"
	"sync"
	"time"
)

const (
	statsKey          = "stats"
	statsEvery        = 30 * time.Second
	maxTrackedUsers   = 20000 // memory bound for unique press deduplication
	maxUniquePerTag   = 5000
	maxStatKeys       = 500
)

// Count tracks sent messages, total button clicks, and deduplicated unique-user clicks.
type Count struct {
	Sent          int64 `json:"sent"`
	Presses       int64 `json:"presses"`
	UniquePresses int64 `json:"unique_presses,omitempty"`
	Since         int64 `json:"since"`
}

// Stats tracks message performance with anti-inflation deduplication.
type Stats struct {
	kv  *KV
	log *slog.Logger
	now func() time.Time

	mu        sync.Mutex
	counts    map[string]Count
	seenUsers map[string]map[int64]struct{} // in-memory unique click dedupe per tag
	seenTotal int
	dirty     bool
	loaded    bool
}

func NewStats(kv *KV, log *slog.Logger, now func() time.Time) *Stats {
	return &Stats{
		kv:        kv,
		log:       log,
		now:       now,
		counts:    map[string]Count{},
		seenUsers: map[string]map[int64]struct{}{},
	}
}

// ValidStatTag ensures untrusted callback tags cannot inject arbitrary keys into Stats/KV.
func ValidStatTag(tag string) bool {
	if len(tag) < 3 || len(tag) > 40 {
		return false
	}
	prefix, rest, ok := strings.Cut(tag, ".")
	if !ok || rest == "" {
		return false
	}
	switch prefix {
	case "r", "m", "b", "h":
		for _, r := range rest {
			if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '.') {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func (s *Stats) Sent(key string) {
	if s == nil || !ValidStatTag(key) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.counts[key]; !exists && len(s.counts) >= maxStatKeys {
		// Evict the oldest broadcast key so long-running bots never permanently stop recording stats.
		var victim string
		var oldest int64
		for k, v := range s.counts {
			if strings.HasPrefix(k, "b.") && (victim == "" || v.Since < oldest) {
				victim, oldest = k, v.Since
			}
		}
		if victim == "" {
			return
		}
		delete(s.counts, victim)
		if m, ok := s.seenUsers[victim]; ok {
			s.seenTotal -= len(m)
			delete(s.seenUsers, victim)
		}
	}
	c := s.counts[key]
	if c.Since == 0 {
		c.Since = s.now().Unix()
	}
	c.Sent++
	s.counts[key] = c
	s.dirty = true
}

// PruneOlder removes stat keys matching prefix whose Since timestamp is older than maxAge.
func (s *Stats) PruneOlder(prefix string, maxAge time.Duration) {
	if s == nil || maxAge <= 0 {
		return
	}
	cutoff := s.now().Add(-maxAge).Unix()
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, c := range s.counts {
		if strings.HasPrefix(k, prefix) && c.Since > 0 && c.Since < cutoff {
			delete(s.counts, k)
			if m, ok := s.seenUsers[k]; ok {
				s.seenTotal -= len(m)
				delete(s.seenUsers, k)
			}
			s.dirty = true
		}
	}
}

// Pressed records a button click for tag; if tgID > 0, UniquePresses counts each user at most once.
func (s *Stats) Pressed(key string, tgID int64) {
	if s == nil || !ValidStatTag(key) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Only count clicks for tags that were actually sent by the bot (prevents forged callback KV/RAM pollution).
	c, exists := s.counts[key]
	if !exists {
		return
	}
	c.Presses++
	if tgID > 0 {
		if s.seenTotal >= maxTrackedUsers {
			// Reset oldest dedupe buckets to keep memory strictly bounded.
			s.seenUsers = map[string]map[int64]struct{}{}
			s.seenTotal = 0
		}
		m := s.seenUsers[key]
		if m == nil {
			m = map[int64]struct{}{}
			s.seenUsers[key] = m
		}
		if _, already := m[tgID]; !already && len(m) < maxUniquePerTag {
			m[tgID] = struct{}{}
			s.seenTotal++
			c.UniquePresses++
		}
	}
	s.counts[key] = c
	s.dirty = true
}

func (s *Stats) All() map[string]Count {
	if s == nil {
		return map[string]Count{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.counts)
}

func (s *Stats) Forget(keep func(key string) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.counts {
		if !keep(k) {
			delete(s.counts, k)
			if m, ok := s.seenUsers[k]; ok {
				s.seenTotal -= len(m)
				delete(s.seenUsers, k)
			}
			s.dirty = true
		}
	}
}

func (s *Stats) Load(ctx context.Context) error {
	b, _, err := s.kv.Get(ctx, statsKey)
	stored := map[string]Count{}
	switch {
	case errors.Is(err, ErrNotFound):
	case err != nil:
		return err
	default:
		if err := json.Unmarshal(b, &stored); err != nil {
			s.log.Warn("stats: corrupt stored counts reset", "err", err)
			stored = map[string]Count{}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, c := range s.counts {
		st := stored[k]
		st.Sent += c.Sent
		st.Presses += c.Presses
		st.UniquePresses += c.UniquePresses
		if st.Since == 0 {
			st.Since = c.Since
		}
		stored[k] = st
	}
	s.counts, s.loaded = stored, true
	return nil
}

func (s *Stats) Flush(ctx context.Context) {
	s.mu.Lock()
	if !s.loaded || !s.dirty {
		s.mu.Unlock()
		return
	}
	b, err := json.Marshal(s.counts)
	s.dirty = false
	s.mu.Unlock()
	if err != nil {
		return
	}
	if _, err := s.kv.Put(ctx, statsKey, b, 0, 0); err != nil {
		s.mu.Lock()
		s.dirty = true
		s.mu.Unlock()
		if ctx.Err() == nil {
			s.log.Warn("stats: write", "err", err)
		}
	}
}

func (s *Stats) Run(ctx context.Context) {
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	for wait := time.Second; ctx.Err() == nil; wait = min(2*wait, time.Minute) {
		if err := s.Load(ctx); err == nil {
			break
		}
		timer.Reset(wait)
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
	t := time.NewTicker(statsEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			fctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			s.Flush(fctx)
			cancel()
			return
		case <-t.C:
			s.Flush(ctx)
		}
	}
}
