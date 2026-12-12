package guard

import (
	"testing"
	"time"
)

func TestInteractionRateLimitAndRefill(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	g := New(Config{Enabled: true, MsgRate: 1, MsgBurst: 3, LinkMaxAttempts: 2, LinkWindowMin: 10}, func() time.Time { return now })

	for i := range 3 {
		if !g.AllowInteraction(42) {
			t.Fatalf("burst call %d should be allowed", i)
		}
	}
	if g.AllowInteraction(42) {
		t.Fatal("4th immediate call should be rate limited")
	}
	if !g.AllowInteraction(99) {
		t.Fatal("different user should not be affected")
	}
	now = now.Add(2 * time.Second)
	if !g.AllowInteraction(42) {
		t.Fatal("bucket should refill after 2 seconds")
	}
	if m := g.Snapshot(); m.RateLimited != 1 {
		t.Fatalf("RateLimited = %d, want 1", m.RateLimited)
	}
}

func TestLinkAttemptAntiBruteforce(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	g := New(Config{Enabled: true, MsgRate: 5, MsgBurst: 5, LinkMaxAttempts: 2, LinkWindowMin: 5}, func() time.Time { return now })

	if !g.AllowLinkAttempt(7) || !g.AllowLinkAttempt(7) {
		t.Fatal("first two link attempts should be allowed")
	}
	if g.AllowLinkAttempt(7) {
		t.Fatal("third attempt inside window must be blocked")
	}
	now = now.Add(6 * time.Minute)
	if !g.AllowLinkAttempt(7) {
		t.Fatal("attempt after window expires should be allowed")
	}
	if m := g.Snapshot(); m.LinkThrottled != 1 {
		t.Fatalf("LinkThrottled = %d, want 1", m.LinkThrottled)
	}
}

func TestFreshButtonCooldown(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	g := New(DefaultConfig(), func() time.Time { return now })

	if !g.AllowFreshButton(11) {
		t.Fatal("first fresh press should pass")
	}
	if g.AllowFreshButton(11) {
		t.Fatal("immediate repeat fresh press should be throttled")
	}
	now = now.Add(3 * time.Second)
	if !g.AllowFreshButton(11) {
		t.Fatal("fresh press after cooldown should pass")
	}
}

func TestDisabledGuardAllowsAll(t *testing.T) {
	g := New(Config{Enabled: false}, nil)
	for range 20 {
		if !g.AllowInteraction(1) || !g.AllowLinkAttempt(1) || !g.AllowFreshButton(1) {
			t.Fatal("disabled guard must allow all calls")
		}
	}
}
