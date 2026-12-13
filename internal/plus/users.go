package plus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Sub struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	State      string     `json:"state"`
	TariffID   *int64     `json:"tariff_id"`
	TariffName string     `json:"tariff_name"`
	ExpiresAt  *time.Time `json:"expires_at"`
	TgID       *int64     `json:"tg_id"`
}

func (s Sub) Works() bool {
	return s.State == "active" || s.State == "expiring" || s.State == "limited"
}

var ErrNoUsersAll = errors.New("the addon has no permission users:all")

type Users struct {
	base, token string
	hc          *http.Client
	log         *slog.Logger

	mu      sync.Mutex
	byTg    map[int64][]Sub
	at      time.Time
	err     error
	reading chan struct{}
	linked  func(context.Context, int64) ([]int64, error)
	wake    chan struct{}
}

func NewUsers(base, token string, log *slog.Logger) *Users {
	return &Users{base: strings.TrimRight(base, "/"), token: token, hc: &http.Client{Timeout: 20 * time.Second}, log: log, wake: make(chan struct{}, 1)}
}

func NewSDKUsers(client *http.Client, log *slog.Logger, linked func(context.Context, int64) ([]int64, error)) *Users {
	return &Users{base: "http://sdk", hc: client, log: log, linked: linked, wake: make(chan struct{}, 1)}
}

// Wake triggers an immediate background refresh (e.g. right after SDK credentials are saved).
func (u *Users) Wake() {
	if u.wake == nil {
		return
	}
	select {
	case u.wake <- struct{}{}:
	default:
	}
}

func (u *Users) get(ctx context.Context, path string, q url.Values, out any) error {
	ref := u.base + path
	if len(q) > 0 {
		ref += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ref, nil)
	if err != nil {
		return err
	}
	if u.token != "" {
		req.Header.Set("Authorization", "Bearer "+u.token)
	}
	resp, err := u.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	switch resp.StatusCode {
	case http.StatusOK:
		return json.Unmarshal(b, out)
	case http.StatusForbidden:
		if u.linked != nil {
			return errors.New("SDK не разрешил чтение подписчиков")
		}
		return ErrNoUsersAll
	case http.StatusNotFound:
		return ErrNotFound
	}
	return fmt.Errorf("users: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
}

type usersPage struct {
	Users []Sub  `json:"users"`
	Next  *int64 `json:"next"`
}

func (u *Users) All(ctx context.Context) ([]Sub, error) {
	var out []Sub
	after := int64(0)
	for range 10000 {
		q := url.Values{"limit": {"50"}}
		if after > 0 {
			q.Set("after", strconv.FormatInt(after, 10))
		}
		var p usersPage
		if err := u.get(ctx, "/users", q, &p); err != nil {
			return nil, err
		}
		out = append(out, p.Users...)
		if p.Next == nil {
			return out, nil
		}
		after = *p.Next
	}
	return out, errors.New("users: pagination did not terminate")
}

func (u *Users) OfTg(ctx context.Context, tg int64) ([]Sub, error) {
	if u.linked != nil {
		ids, err := u.linked(ctx, tg)
		if err != nil {
			return nil, err
		}
		var out []Sub
		for _, id := range ids {
			s, err := u.One(ctx, id)
			if errors.Is(err, ErrNotFound) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if s.TgID != nil && *s.TgID == tg {
				out = append(out, s)
			}
		}
		return out, nil
	}
	var out []Sub
	after := int64(0)
	for range 50 {
		q := url.Values{"q": {strconv.FormatInt(tg, 10)}, "limit": {"100"}}
		if after > 0 {
			q.Set("after", strconv.FormatInt(after, 10))
		}
		var p usersPage
		if err := u.get(ctx, "/users", q, &p); err != nil {
			return nil, err
		}
		for _, s := range p.Users {
			if s.TgID != nil && *s.TgID == tg {
				out = append(out, s)
			}
		}
		if p.Next == nil {
			break
		}
		after = *p.Next
	}
	return out, nil
}

func (u *Users) TariffNames(ctx context.Context) ([]string, error) {
	var names []string
	err := u.get(ctx, "/tariffs", nil, &names)
	return names, err
}

func (u *Users) One(ctx context.Context, id int64) (Sub, error) {
	var s Sub
	err := u.get(ctx, "/users/"+strconv.FormatInt(id, 10), nil, &s)
	return s, err
}

func (u *Users) Refresh(ctx context.Context) error {
	u.mu.Lock()
	if ch := u.reading; ch != nil {
		u.mu.Unlock()
		select {
		case <-ch:
			u.mu.Lock()
			err := u.err
			u.mu.Unlock()
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	ch := make(chan struct{})
	u.reading = ch
	u.mu.Unlock()

	defer func() {
		u.mu.Lock()
		if u.reading == ch {
			u.reading = nil
		}
		u.mu.Unlock()
		close(ch)
	}()

	all, err := u.All(ctx)
	u.mu.Lock()
	defer u.mu.Unlock()
	u.err = err
	if err != nil {
		return err
	}
	byTg := map[int64][]Sub{}
	for _, s := range all {
		if s.TgID != nil && *s.TgID > 0 {
			byTg[*s.TgID] = append(byTg[*s.TgID], s)
		}
	}
	u.byTg, u.at = byTg, time.Now()
	return nil
}

// Snapshot returns the last known subscribers map. A transient refresh error does not
// invalidate a previously loaded snapshot (callers still check !at.IsZero()).
func (u *Users) Snapshot() (byTg map[int64][]Sub, at time.Time, err error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.at.IsZero() {
		return u.byTg, u.at, nil
	}
	return u.byTg, u.at, u.err
}

func (u *Users) Run(ctx context.Context, every time.Duration, seed func(map[int64][]Sub)) {
	told := ""
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	for {
		err := u.Refresh(ctx)
		switch {
		case err == nil:
			told = ""
			if seed != nil {
				byTg, _, _ := u.Snapshot()
				seed(byTg)
			}
		case ctx.Err() != nil:
			return
		case err.Error() != told:
			told = err.Error()
			u.log.Warn("subscribers: read", "err", err)
		}
		wait := every
		if err != nil && !errors.Is(err, ErrNoUsersAll) {
			wait = min(every, time.Minute)
		}
		timer.Reset(wait)
		select {
		case <-ctx.Done():
			return
		case <-u.wake:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		case <-timer.C:
		}
	}
}

func Has(subs []Sub) bool {
	for _, s := range subs {
		if s.Works() {
			return true
		}
	}
	return false
}

type Self struct {
	ID          string   `json:"id"`
	Version     string   `json:"version"`
	Permissions []string `json:"permissions"`
}

func (u *Users) Self(ctx context.Context) (Self, error) {
	var s Self
	err := u.get(ctx, "/self", nil, &s)
	return s, err
}
