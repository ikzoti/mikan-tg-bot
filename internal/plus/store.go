package plus

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

const settingsKey = "settings"
const refreshEvery = 2 * time.Minute

// Store keeps Settings in Panel KV and caches the current version in memory.
type Store struct {
	kv  *KV
	log *slog.Logger

	cur      atomic.Pointer[Settings]
	loaded   atomic.Bool
	save     sync.Mutex
	ver      int64
	check    func(*Settings) error
	onChange func(*Settings)
}

func (s *Store) Check(f func(*Settings) error) { s.check = f }
func (s *Store) OnChange(f func(*Settings))    { s.onChange = f }

func NewStore(kv *KV, log *slog.Logger) *Store {
	s := &Store{kv: kv, log: log}
	d := Default()
	s.cur.Store(&d)
	return s
}

func (s *Store) Get() *Settings { return s.cur.Load() }
func (s *Store) Loaded() bool   { return s.loaded.Load() }

func (s *Store) Load(ctx context.Context) error {
	s.save.Lock()
	defer s.save.Unlock()
	b, ver, err := s.kv.Get(ctx, settingsKey)
	if errors.Is(err, ErrNotFound) {
		if s.loaded.Load() && s.ver == -1 {
			return nil
		}
		d := Default()
		s.cur.Store(&d)
		s.ver = -1
		s.loaded.Store(true)
		if s.onChange != nil {
			s.onChange(&d)
		}
		return nil
	}
	if err != nil {
		return err
	}
	if s.loaded.Load() && ver > 0 && ver == s.ver {
		return nil
	}
	next := Default()
	if err := json.Unmarshal(b, &next); err != nil {
		return err
	}
	next.Normalize()
	s.cur.Store(&next)
	s.ver = ver
	s.loaded.Store(true)
	if s.onChange != nil {
		s.onChange(&next)
	}
	return nil
}

func (s *Store) Run(ctx context.Context) {
	told := false
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	for {
		if err := s.Load(ctx); err != nil && ctx.Err() == nil {
			if !told {
				s.log.Warn("settings: read", "err", err)
				told = true
			}
		} else {
			told = false
		}
		wait := refreshEvery
		if !s.loaded.Load() {
			wait = 3 * time.Second
		}
		timer.Reset(wait)
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
}

// Validate normalizes and validates next (including custom text checks and the 64 KiB KV cap) without saving.
func (s *Store) Validate(next Settings) error {
	next.Normalize()
	if err := next.Valid(); err != nil {
		return err
	}
	if s.check != nil {
		if err := s.check(&next); err != nil {
			return err
		}
	}
	b, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if len(b) > 64<<10 {
		return &FieldError{"", "настройки превысили лимит KV панели (64 КБ)"}
	}
	return nil
}

func (s *Store) Save(ctx context.Context, next Settings) (*Settings, error) {
	s.save.Lock()
	defer s.save.Unlock()
	next.Normalize()
	if err := next.Valid(); err != nil {
		return nil, err
	}
	if s.check != nil {
		if err := s.check(&next); err != nil {
			return nil, err
		}
	}
	next.Saved = time.Now().Unix()
	b, err := json.Marshal(next)
	if err != nil {
		return nil, err
	}
	if len(b) > 64<<10 {
		return nil, &FieldError{"", "настройки превысили лимит KV панели (64 КБ)"}
	}
	ver, err := s.kv.Put(ctx, settingsKey, b, 0, 0)
	if err != nil {
		return nil, err
	}
	s.cur.Store(&next)
	s.ver = ver
	s.loaded.Store(true)
	if s.onChange != nil {
		s.onChange(&next)
	}
	return &next, nil
}

func (s *Store) Use(next Settings) {
	next.Normalize()
	s.cur.Store(&next)
	s.loaded.Store(true)
	if s.onChange != nil {
		s.onChange(&next)
	}
}
