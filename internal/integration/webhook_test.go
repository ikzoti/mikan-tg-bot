package integration

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"mikanbot/internal/events"
	"mikanbot/internal/plus"
	"mikanbot/internal/plus/plustest"
)

func signReq(secret string, ts int64, body []byte) (string, string) {
	stamp := strconv.FormatInt(ts, 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(stamp + "."))
	mac.Write(body)
	return stamp, "v1=" + hex.EncodeToString(mac.Sum(nil))
}

func TestWebhookNoHeadOfLineBlockingAndDLQ(t *testing.T) {
	_, srv := plustest.NewKV("tok")
	defer srv.Close()
	kv := plus.NewKV(srv.URL+"/panel/v2", "tok", nil)
	conn := New(kv, "")
	secret := "whsec_0123456789abcdef0123456789abcdef01234567"
	if err := conn.Save(context.Background(), Credentials{Secret: secret}); err != nil {
		t.Fatal(err)
	}

	now := time.Unix(1_700_000_000, 0)
	inbox := NewInbox(kv, conn)
	inbox.now = func() time.Time { return now }

	post := func(id int64, typ string) int {
		ev := events.Event{ID: id, Type: typ, TgID: 100}
		body, _ := json.Marshal(ev)
		req := httptest.NewRequest(http.MethodPost, "/webhooks/mikan", bytes.NewReader(body))
		stamp, sig := signReq(secret, now.Unix(), body)
		req.Header.Set("X-Mikan-Timestamp", stamp)
		req.Header.Set("X-Mikan-Signature", sig)
		req.Header.Set("X-Mikan-Event", typ)
		req.Header.Set("X-Mikan-Event-Id", strconv.FormatInt(id, 10))
		rr := httptest.NewRecorder()
		inbox.ServeHTTP(rr, req)
		return rr.Code
	}

	if code := post(1, "node.down"); code != http.StatusNoContent {
		t.Fatalf("event 1 HTTP %d", code)
	}
	if code := post(2, "payment.paid"); code != http.StatusNoContent {
		t.Fatalf("event 2 HTTP %d", code)
	}

	var delivered []int64
	failFirst := true
	deliver := func(_ context.Context, e events.Event) error {
		if e.ID == 1 && failFirst {
			return errors.New("temporary failure")
		}
		delivered = append(delivered, e.ID)
		return nil
	}

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	wait, err := inbox.drain(context.Background(), log, deliver)
	if err != nil {
		t.Fatal(err)
	}
	if wait >= idleDrainInterval {
		t.Fatalf("expected short retry wait after failure, got %v", wait)
	}
	// Event 2 MUST be delivered immediately even though Event 1 failed!
	if len(delivered) != 1 || delivered[0] != 2 {
		t.Fatalf("delivered = %v, want [2] (no head-of-line blocking)", delivered)
	}

	// Exhaust retries on Event 1 so it moves to DLQ.
	for i := 1; i < maxAttempts; i++ {
		now = now.Add(20 * time.Minute)
		if _, err := inbox.drain(context.Background(), log, deliver); err != nil {
			t.Fatal(err)
		}
	}

	diag := inbox.Diagnostics(context.Background())
	if diag.QueueCount != 0 {
		t.Fatalf("QueueCount = %d, want 0 after DLQ", diag.QueueCount)
	}
	if len(diag.DLQ) != 1 || diag.DLQ[0].Event.ID != 1 {
		t.Fatalf("DLQ = %+v, want event 1", diag.DLQ)
	}

	// Retry from DLQ after fixing the downstream failure.
	failFirst = false
	if err := inbox.RetryDLQ(context.Background(), diag.DLQ[0].Key); err != nil {
		t.Fatal(err)
	}
	wait, err = inbox.drain(context.Background(), log, deliver)
	if err != nil {
		t.Fatal(err)
	}
	if wait != idleDrainInterval {
		t.Fatalf("expected idle drain wait %v when queue is empty, got %v", idleDrainInterval, wait)
	}
	if len(delivered) != 2 || delivered[1] != 1 {
		t.Fatalf("delivered after DLQ retry = %v, want [2, 1]", delivered)
	}
	if len(inbox.Diagnostics(context.Background()).DLQ) != 0 {
		t.Fatal("DLQ should be empty after retry")
	}
}

func TestWebhookRejectsInvalidSignatureAndReplay(t *testing.T) {
	_, srv := plustest.NewKV("tok")
	defer srv.Close()
	kv := plus.NewKV(srv.URL+"/panel/v2", "tok", nil)
	conn := New(kv, "")
	secret := "whsec_0123456789abcdef0123456789abcdef01234567"
	_ = conn.Save(context.Background(), Credentials{Secret: secret})

	now := time.Unix(1_700_000_000, 0)
	inbox := NewInbox(kv, conn)
	inbox.now = func() time.Time { return now }

	body := []byte(`{"id":9,"type":"webhook.test"}`)
	// Expired timestamp (>300s old) must be rejected with 401.
	stamp, sig := signReq(secret, now.Unix()-400, body)
	req := httptest.NewRequest(http.MethodPost, "/webhooks/mikan", bytes.NewReader(body))
	req.Header.Set("X-Mikan-Timestamp", stamp)
	req.Header.Set("X-Mikan-Signature", sig)
	req.Header.Set("X-Mikan-Event", "webhook.test")
	req.Header.Set("X-Mikan-Event-Id", "9")
	rr := httptest.NewRecorder()
	inbox.ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expired timestamp status = %d, want 401", rr.Code)
	}

	// Valid webhook.test returns 204 and records LastTestAt.
	stamp, sig = signReq(secret, now.Unix(), body)
	req = httptest.NewRequest(http.MethodPost, "/webhooks/mikan", bytes.NewReader(body))
	req.Header.Set("X-Mikan-Timestamp", stamp)
	req.Header.Set("X-Mikan-Signature", sig)
	req.Header.Set("X-Mikan-Event", "webhook.test")
	req.Header.Set("X-Mikan-Event-Id", "9")
	rr = httptest.NewRecorder()
	inbox.ServeHTTP(rr, req)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("valid test status = %d, want 204", rr.Code)
	}
	if inbox.Diagnostics(context.Background()).LastTestAt != now.Unix() {
		t.Fatal("LastTestAt was not updated")
	}
}
