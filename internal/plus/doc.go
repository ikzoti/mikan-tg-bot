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

// Doc is one JSON value of the panel's store kept in memory.
type Doc[T any] struct {
	kv    *KV
	key   string
	log   *slog.Logger
	def   func() T
	norm  func(*T)
	valid func(next, prev *T) error

	cur    atomic.Pointer[T]
	loaded atomic.Bool
	save   sync.Mutex
	ver    int64
}

func newDoc[T any](kv *KV, key string, log *slog.Logger, def func() T, norm func(*T), valid func(next, prev *T) error) *Doc[T] {
	d := &Doc[T]{kv: kv, key: key, log: log, def: def, norm: norm, valid: valid}
	v := def()
	d.cur.Store(&v)
	return d
}

// NewMenu is the admin's unified menu in the panel's store.
func NewMenu(kv *KV, log *slog.Logger) *Doc[Menu] {
	return newDoc(kv, menuKey, log, DefaultMenu, (*Menu).Normalize, func(next, _ *Menu) error { return next.Valid() })
}

// NewAuto is the admin's automatic messages and webhook reactions in the panel's store.
func NewAuto(kv *KV, log *slog.Logger, now func() time.Time) *Doc[Auto] {
	return newDoc(kv, autoKey, log, DefaultAuto, (*Auto).Normalize, func(next, prev *Auto) error {
		if err := next.Valid(); err != nil {
			return err
		}
		for i := range next.Rules {
			r := &next.Rules[i]
			if old, ok := prev.Rule(r.ID); ok && old.Created > 0 {
				r.Created = old.Created
			} else {
				r.Created = now().Unix()
			}
		}
		return nil
	})
}

func (d *Doc[T]) Get() *T      { return d.cur.Load() }
func (d *Doc[T]) Loaded() bool { return d.loaded.Load() }

func (d *Doc[T]) Load(ctx context.Context) error {
	d.save.Lock()
	defer d.save.Unlock()
	b, ver, err := d.kv.Get(ctx, d.key)
	next := d.def()
	switch {
	case errors.Is(err, ErrNotFound):
		if d.loaded.Load() && d.ver == -1 {
			return nil
		}
		ver = -1
	case err != nil:
		return err
	default:
		if d.loaded.Load() && ver > 0 && ver == d.ver {
			return nil
		}
		if err := json.Unmarshal(b, &next); err != nil {
			return err
		}
	}
	d.norm(&next)
	d.cur.Store(&next)
	d.ver = ver
	d.loaded.Store(true)
	return nil
}

func (d *Doc[T]) Run(ctx context.Context) {
	told := false
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	for {
		if err := d.Load(ctx); err != nil && ctx.Err() == nil {
			if !told {
				d.log.Warn("store: read", "key", d.key, "err", err)
				told = true
			}
		} else {
			told = false
		}
		wait := refreshEvery
		if !d.loaded.Load() {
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

// Validate normalizes and validates next (including the 64 KiB KV cap) without saving.
func (d *Doc[T]) Validate(next T) error {
	d.norm(&next)
	if err := d.valid(&next, d.Get()); err != nil {
		return err
	}
	b, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if len(b) > 64<<10 {
		return &FieldError{"", "слишком много данных: ограничение KV панели — 64 КБ, сократите тексты"}
	}
	return nil
}

func (d *Doc[T]) Save(ctx context.Context, next T, stamp func(*T, int64)) (*T, error) {
	d.save.Lock()
	defer d.save.Unlock()
	d.norm(&next)
	if err := d.valid(&next, d.Get()); err != nil {
		return nil, err
	}
	if stamp != nil {
		stamp(&next, time.Now().Unix())
	}
	b, err := json.Marshal(next)
	if err != nil {
		return nil, err
	}
	if len(b) > 64<<10 {
		return nil, &FieldError{"", "слишком много данных: ограничение KV панели — 64 КБ, сократите тексты"}
	}
	ver, err := d.kv.Put(ctx, d.key, b, 0, 0)
	if err != nil {
		return nil, err
	}
	d.cur.Store(&next)
	d.ver = ver
	d.loaded.Store(true)
	return &next, nil
}

func (d *Doc[T]) Use(v T) {
	d.norm(&v)
	d.cur.Store(&v)
	d.loaded.Store(true)
}
