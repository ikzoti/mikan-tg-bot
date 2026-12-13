package integration

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"mikanbot/internal/events"
	"mikanbot/internal/plus"
)

const (
	queuePrefix      = "hook.queue."
	donePrefix       = "hook.done."
	dlqPrefix        = "hook.dlq."
	maxAttempts      = 8
	recentLimit      = 50
	dlqTTL           = 14 * 24 * time.Hour
	doneTTL          = 8 * 24 * time.Hour
	idleDrainInterval = time.Minute
	errDrainInterval  = 10 * time.Second
)

type queuedEvent struct {
	Event    events.Event `json:"event"`
	Next     int          `json:"next"`
	Attempts int          `json:"attempts,omitempty"`
	NextAt   int64        `json:"next_at,omitempty"`
	LastErr  string       `json:"last_err,omitempty"`
}

// DeadEvent is a webhook event that exceeded retry limits or failed parsing.
type DeadEvent struct {
	Key      string       `json:"key"`
	Event    events.Event `json:"event"`
	Attempts int          `json:"attempts"`
	LastErr  string       `json:"last_err"`
	FailedAt int64        `json:"failed_at"`
}

// LogEntry records a recent webhook delivery attempt for panel diagnostics.
type LogEntry struct {
	ID       int64  `json:"id"`
	Type     string `json:"type"`
	Status   string `json:"status"` // delivered, retry, dlq, test, ignored
	At       int64  `json:"at"`
	Attempts int    `json:"attempts,omitempty"`
	Error    string `json:"error,omitempty"`
}

// DiagnosticsView summarizes webhook inbox health for the admin panel.
type DiagnosticsView struct {
	QueueCount     int         `json:"queue_count"`
	DLQ            []DeadEvent `json:"dlq"`
	Recent         []LogEntry  `json:"recent"`
	LastReceivedAt int64       `json:"last_received_at,omitempty"`
	LastTestAt     int64       `json:"last_test_at,omitempty"`
}

// Inbox verifies signed Mikan webhooks, stores them durably, and delivers them
// with per-event exponential backoff and a dead-letter queue (no head-of-line blocking).
type Inbox struct {
	kv   *plus.KV
	conn *Connection
	now  func() time.Time
	wake chan struct{}

	mu             sync.Mutex
	recent         []LogEntry
	lastReceivedAt int64
	lastTestAt     int64
}

func NewInbox(kv *plus.KV, conn *Connection) *Inbox {
	return &Inbox{kv: kv, conn: conn, now: time.Now, wake: make(chan struct{}, 1)}
}

func (q *Inbox) record(entry LogEntry) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.recent = append([]LogEntry{entry}, q.recent...)
	if len(q.recent) > recentLimit {
		q.recent = q.recent[:recentLimit]
	}
}

func signed(secret, stamp, header string, body []byte, now time.Time) bool {
	ts, err := strconv.ParseInt(stamp, 10, 64)
	if secret == "" || err != nil || ts < now.Unix()-300 || ts > now.Unix()+300 {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(stamp + "."))
	mac.Write(body)
	expected := mac.Sum(nil)
	for _, part := range strings.FieldsFunc(header, func(r rune) bool { return r == ' ' || r == ',' }) {
		if val, ok := strings.CutPrefix(part, "v1="); ok {
			given, err := hex.DecodeString(val)
			if err == nil && hmac.Equal(expected, given) {
				return true
			}
		}
	}
	return false
}

func (q *Inbox) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	c, err := q.conn.Get(r.Context())
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	now := q.now()
	if !signed(c.Secret, r.Header.Get("X-Mikan-Timestamp"), r.Header.Get("X-Mikan-Signature"), body, now) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var e events.Event
	if json.Unmarshal(body, &e) != nil || e.Type == "" || e.Type != r.Header.Get("X-Mikan-Event") || strconv.FormatInt(e.ID, 10) != r.Header.Get("X-Mikan-Event-Id") {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	q.mu.Lock()
	q.lastReceivedAt = now.Unix()
	if e.Type == "webhook.test" {
		q.lastTestAt = now.Unix()
	}
	q.mu.Unlock()

	if e.Type == "webhook.test" {
		q.record(LogEntry{ID: e.ID, Type: e.Type, Status: "test", At: now.Unix()})
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if !slices.Contains(plus.HookTypes, e.Type) {
		q.record(LogEntry{ID: e.ID, Type: e.Type, Status: "ignored", At: now.Unix()})
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if e.ID <= 0 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	key := fmt.Sprintf("%020d", e.ID)
	_, _, err = q.kv.Get(r.Context(), donePrefix+key)
	if errors.Is(err, plus.ErrNotFound) {
		data, _ := json.Marshal(queuedEvent{Event: e})
		_, err = q.kv.Put(r.Context(), queuePrefix+key, data, -1, 0)
		if errors.Is(err, plus.ErrConflict) {
			err = nil
		}
	}
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	q.poke()
	w.WriteHeader(http.StatusNoContent)
}

func (q *Inbox) poke() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *Inbox) Run(ctx context.Context, log *slog.Logger, deliver ...func(context.Context, events.Event) error) {
	timer := time.NewTimer(idleDrainInterval)
	defer timer.Stop()
	for ctx.Err() == nil {
		wait, err := q.drain(ctx, log, deliver...)
		if err != nil && ctx.Err() == nil {
			log.Warn("webhook drain", "err", err)
			wait = errDrainInterval
		}
		timer.Reset(wait)
		select {
		case <-ctx.Done():
			return
		case <-q.wake:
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

func retryDelay(attempt int) time.Duration {
	switch {
	case attempt <= 1:
		return 5 * time.Second
	case attempt == 2:
		return 15 * time.Second
	case attempt == 3:
		return time.Minute
	case attempt == 4:
		return 5 * time.Minute
	default:
		return 15 * time.Minute
	}
}

func (q *Inbox) drain(ctx context.Context, log *slog.Logger, deliver ...func(context.Context, events.Event) error) (time.Duration, error) {
	keys, err := q.kv.Keys(ctx, queuePrefix)
	if err != nil {
		return errDrainInterval, err
	}
	nextWait := idleDrainInterval
	noteWait := func(untilUnix int64, now time.Time) {
		if d := time.Until(time.Unix(untilUnix, 0)); untilUnix > now.Unix() {
			if d = time.Unix(untilUnix, 0).Sub(now); d < nextWait {
				nextWait = max(d, time.Second)
			}
		}
	}
	now := q.now()
	for _, key := range keys {
		if ctx.Err() != nil {
			return errDrainInterval, ctx.Err()
		}
		idSuffix := strings.TrimPrefix(key, queuePrefix)
		doneKey := donePrefix + idSuffix
		_, _, err := q.kv.Get(ctx, doneKey)
		if err == nil {
			_ = q.kv.Delete(ctx, key)
			continue
		}
		if !errors.Is(err, plus.ErrNotFound) {
			return errDrainInterval, err
		}
		data, _, err := q.kv.Get(ctx, key)
		if errors.Is(err, plus.ErrNotFound) {
			continue
		}
		if err != nil {
			return errDrainInterval, err
		}
		var item queuedEvent
		if err := json.Unmarshal(data, &item); err != nil {
			// Corrupted payload must never block the rest of the queue.
			q.moveToDLQ(ctx, idSuffix, queuedEvent{}, "corrupt queue entry: "+err.Error())
			_ = q.kv.Delete(ctx, key)
			continue
		}
		if item.NextAt > now.Unix() {
			// Waiting for backoff; continue draining other events without head-of-line blocking.
			noteWait(item.NextAt, now)
			continue
		}
		var deliverErr error
		for item.Next < len(deliver) {
			if err := deliver[item.Next](ctx, item.Event); err != nil {
				deliverErr = err
				break
			}
			item.Next++
			if item.Next < len(deliver) {
				if updated, mErr := json.Marshal(item); mErr == nil {
					_, _ = q.kv.Put(ctx, key, updated, 0, 0)
				}
			}
		}
		if deliverErr != nil {
			item.Attempts++
			item.LastErr = deliverErr.Error()
			if item.Attempts >= maxAttempts {
				q.moveToDLQ(ctx, idSuffix, item, deliverErr.Error())
				_ = q.kv.Delete(ctx, key)
				if log != nil {
					log.Error("webhook moved to DLQ", "event_id", item.Event.ID, "type", item.Event.Type, "attempts", item.Attempts, "err", deliverErr)
				}
			} else {
				item.NextAt = now.Add(retryDelay(item.Attempts)).Unix()
				noteWait(item.NextAt, now)
				if updated, mErr := json.Marshal(item); mErr == nil {
					_, _ = q.kv.Put(ctx, key, updated, 0, 0)
				}
				q.record(LogEntry{
					ID:       item.Event.ID,
					Type:     item.Event.Type,
					Status:   "retry",
					At:       now.Unix(),
					Attempts: item.Attempts,
					Error:    item.LastErr,
				})
				if log != nil {
					log.Warn("webhook retry scheduled", "event_id", item.Event.ID, "type", item.Event.Type, "attempt", item.Attempts, "err", deliverErr)
				}
			}
			// Continue to the next key so one bad event never blocks subsequent events.
			continue
		}
		if _, err := q.kv.Put(ctx, doneKey, []byte("1"), 0, doneTTL); err != nil {
			return errDrainInterval, err
		}
		_ = q.kv.Delete(ctx, key)
		q.record(LogEntry{
			ID:       item.Event.ID,
			Type:     item.Event.Type,
			Status:   "delivered",
			At:       now.Unix(),
			Attempts: item.Attempts + 1,
		})
	}
	return nextWait, nil
}

func (q *Inbox) moveToDLQ(ctx context.Context, idSuffix string, item queuedEvent, reason string) {
	now := q.now().Unix()
	dead := DeadEvent{
		Key:      idSuffix,
		Event:    item.Event,
		Attempts: item.Attempts,
		LastErr:  reason,
		FailedAt: now,
	}
	if b, err := json.Marshal(dead); err == nil {
		_, _ = q.kv.Put(ctx, dlqPrefix+idSuffix, b, 0, dlqTTL)
	}
	q.record(LogEntry{
		ID:       item.Event.ID,
		Type:     item.Event.Type,
		Status:   "dlq",
		At:       now,
		Attempts: item.Attempts,
		Error:    reason,
	})
}

// Diagnostics returns current queue depth, DLQ items, and recent delivery log.
func (q *Inbox) Diagnostics(ctx context.Context) DiagnosticsView {
	q.mu.Lock()
	recent := slices.Clone(q.recent)
	lastRecv := q.lastReceivedAt
	lastTest := q.lastTestAt
	q.mu.Unlock()
	if recent == nil {
		recent = []LogEntry{}
	}
	v := DiagnosticsView{
		DLQ:            []DeadEvent{},
		Recent:         recent,
		LastReceivedAt: lastRecv,
		LastTestAt:     lastTest,
	}
	if q.kv == nil {
		return v
	}
	if qKeys, err := q.kv.Keys(ctx, queuePrefix); err == nil {
		v.QueueCount = len(qKeys)
	}
	if dKeys, err := q.kv.Keys(ctx, dlqPrefix); err == nil {
		for _, k := range dKeys {
			if len(v.DLQ) >= 50 {
				break
			}
			b, _, err := q.kv.Get(ctx, k)
			if err != nil {
				continue
			}
			var dead DeadEvent
			if json.Unmarshal(b, &dead) == nil {
				if dead.Key == "" {
					dead.Key = strings.TrimPrefix(k, dlqPrefix)
				}
				v.DLQ = append(v.DLQ, dead)
			}
		}
	}
	return v
}

func validDLQKey(key string) bool {
	if key == "" || len(key) > 32 {
		return false
	}
	for _, r := range key {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// RetryDLQ moves a dead-letter event back to the active queue for immediate delivery.
func (q *Inbox) RetryDLQ(ctx context.Context, key string) error {
	if !validDLQKey(key) {
		return errors.New("некорректный ключ события")
	}
	b, _, err := q.kv.Get(ctx, dlqPrefix+key)
	if err != nil {
		return err
	}
	var dead DeadEvent
	if err := json.Unmarshal(b, &dead); err != nil {
		return err
	}
	if dead.Event.Type == "" {
		return errors.New("повреждённое событие нельзя повторить")
	}
	requeued, err := json.Marshal(queuedEvent{Event: dead.Event})
	if err != nil {
		return err
	}
	if _, err := q.kv.Put(ctx, queuePrefix+key, requeued, 0, 0); err != nil {
		return err
	}
	_ = q.kv.Delete(ctx, dlqPrefix+key)
	q.poke()
	return nil
}

// DeleteDLQ removes one event from the dead-letter queue.
func (q *Inbox) DeleteDLQ(ctx context.Context, key string) error {
	if !validDLQKey(key) {
		return errors.New("некорректный ключ события")
	}
	return q.kv.Delete(ctx, dlqPrefix+key)
}

// ClearDLQ deletes all dead-letter queue entries.
func (q *Inbox) ClearDLQ(ctx context.Context) error {
	keys, err := q.kv.Keys(ctx, dlqPrefix)
	if err != nil {
		return err
	}
	for _, k := range keys {
		if err := q.kv.Delete(ctx, k); err != nil {
			return err
		}
	}
	return nil
}
