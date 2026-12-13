package plus

import (
	"io"
	"log/slog"
	"testing"
	"time"
)

func TestMenuNormalizeTrimsExpiredAndStarterIsValid(t *testing.T) {
	m := StarterMenu()
	if err := m.Valid(); err != nil {
		t.Fatalf("StarterMenu should be valid: %v", err)
	}
	m.Expired = "  main  "
	m.Normalize()
	if m.Expired != "main" {
		t.Fatalf("Expired = %q, want %q", m.Expired, "main")
	}
	if err := m.Valid(); err != nil {
		t.Fatalf("StarterMenu with trimmed Expired should be valid: %v", err)
	}
}

func TestStatsUniquePressesAndTagValidation(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	st := NewStats(nil, log, time.Now)

	// Spoofed/invalid tags AND unsent valid-format tags must be ignored.
	st.Pressed("evil:tag", 1)
	st.Pressed("x.unknown", 1)
	st.Pressed("b.forged999", 1)
	if len(st.All()) != 0 {
		t.Fatalf("invalid or unsent tags should be ignored, got %+v", st.All())
	}

	st.Sent("b.camp1")
	st.Pressed("b.camp1", 101)
	st.Pressed("b.camp1", 101)
	st.Pressed("b.camp1", 101)
	st.Pressed("b.camp1", 202)

	c := st.All()["b.camp1"]
	if c.Sent != 1 || c.Presses != 4 || c.UniquePresses != 2 {
		t.Fatalf("got %+v, want Sent=1 Presses=4 UniquePresses=2", c)
	}
}

func TestBroadcastValidatesTariffs(t *testing.T) {
	b := Broadcast{
		Audience: "active",
		Tariffs:  []string{"  Standard ", "Standard", "Pro"},
		Message:  Message{Text: "Привет!"},
	}
	if err := b.Valid(); err != nil {
		t.Fatal(err)
	}
	if len(b.Tariffs) != 2 || b.Tariffs[0] != "Standard" || b.Tariffs[1] != "Pro" {
		t.Fatalf("normalized tariffs = %v", b.Tariffs)
	}
}

func TestSettingsScreenMediaNormalizeAndValidate(t *testing.T) {
	s := Default()
	s.ScreenMedia = map[string]Media{
		"sub":     {Kind: "photo", Source: "https://cdn.example/sub.png"},
		"connect": {Kind: "animation", Source: "CgACAgIAAxkBAAIB"},
		"unknown": {Kind: "photo", Source: "https://cdn.example/drop.png"},
		"empty":   {},
	}
	s.Normalize()
	if len(s.ScreenMedia) != 2 {
		t.Fatalf("expected 2 valid screen media entries after Normalize, got %+v", s.ScreenMedia)
	}
	if err := s.Valid(); err != nil {
		t.Fatalf("valid screen media rejected: %v", err)
	}

	s.ScreenMedia["sub"] = Media{Kind: "photo", Source: "javascript:alert(1)"}
	if err := s.Valid(); err == nil {
		t.Fatal("expected invalid URL in screen_media to fail validation")
	}
}
