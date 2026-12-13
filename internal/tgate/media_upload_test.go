package tgate

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

var tinyJPEG = []byte{
	0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01,
	0x01, 0x00, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0xFF, 0xD9,
}

func TestSendMediaDownloadsUploadsAndCachesFileID(t *testing.T) {
	var hostHits atomic.Int32
	mediaHost := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hostHits.Add(1)
		switch r.URL.Path {
		case "/direct.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(tinyJPEG)
		case "/page":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<!doctype html><html><head><meta property="og:image" content="` + "https://" + r.Host + `/direct.jpg" /></head></html>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mediaHost.Close()

	var tgCalls []string
	var lastMultipartCaption string
	var lastMultipartMarkup string
	tgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ct := r.Header.Get("Content-Type")
		w.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(ct, "multipart/form-data") {
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Errorf("parse multipart: %v", err)
			}
			lastMultipartCaption = r.FormValue("caption")
			lastMultipartMarkup = r.FormValue("reply_markup")
			f, hdr, err := r.FormFile("photo")
			if err != nil {
				t.Errorf("missing photo file: %v", err)
			} else {
				data, _ := io.ReadAll(f)
				_ = f.Close()
				if len(data) != len(tinyJPEG) || !strings.HasSuffix(hdr.Filename, ".jpg") {
					t.Errorf("unexpected upload %q len=%d", hdr.Filename, len(data))
				}
			}
			tgCalls = append(tgCalls, "multipart:"+r.FormValue("parse_mode"))
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"result": map[string]any{
					"message_id": 10,
					"chat":       map[string]any{"id": 1, "type": "private"},
					"photo":      []map[string]any{{"file_id": "AgAC_SMALL"}, {"file_id": "AgAC_LARGE"}},
				},
			})
			return
		}
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		photo, _ := payload["photo"].(string)
		tgCalls = append(tgCalls, "json:"+photo)
		if strings.HasPrefix(photo, "https://") {
			if strings.HasSuffix(photo, "/page") {
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": 400, "description": "Bad Request: wrong type of the web page content"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": 400, "description": "Bad Request: failed to get HTTP URL content"})
			return
		}
		if photo == "AgAC_LARGE" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"result": map[string]any{"message_id": 11, "chat": map[string]any{"id": 1, "type": "private"}},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": 400, "description": "Bad Request: wrong file identifier"})
	}))
	defer tgSrv.Close()

	c := NewClient(tgSrv.URL, "0:t", nil)
	c.mediaHC = mediaHost.Client()
	c.Decorate(func(method string, body []byte) ([]byte, bool) {
		return []byte(strings.Replace(string(body), `"text":"Подписка"`, `"text":"Подписка","icon_custom_emoji_id":"555"`, 1)), true
	}, func(method string, err error) {
		t.Errorf("unexpected look refusal on media upload: %s %v", method, err)
	})

	kb := &Keyboard{InlineKeyboard: [][]Button{{{Text: "Подписка", CallbackData: "s"}}}}
	directURL := mediaHost.URL + "/direct.jpg"

	// 1. Direct URL rejected by Telegram -> bot downloads and uploads via multipart, preserving HTML & icons.
	m, err := c.SendMedia(context.Background(), 1, "photo", directURL, "<b>Привет</b>", kb, false)
	if err != nil || m.MessageID != 10 {
		t.Fatalf("first SendMedia failed: err=%v msg=%+v", err, m)
	}
	if lastMultipartCaption != "<b>Привет</b>" {
		t.Fatalf("caption = %q, want <b>Привет</b>", lastMultipartCaption)
	}
	if !strings.Contains(lastMultipartMarkup, `"icon_custom_emoji_id":"555"`) {
		t.Fatalf("markup missing dressed icon: %s", lastMultipartMarkup)
	}
	if hostHits.Load() != 1 {
		t.Fatalf("expected 1 host download, got %d", hostHits.Load())
	}

	// 2. Second call uses cached file_id directly with zero external downloads and no multipart upload.
	m2, err := c.SendMedia(context.Background(), 1, "photo", directURL, "<b>Снова</b>", kb, false)
	if err != nil || m2.MessageID != 11 {
		t.Fatalf("cached SendMedia failed: err=%v msg=%+v", err, m2)
	}
	if hostHits.Load() != 1 {
		t.Fatalf("cached call must not hit external host, hits=%d", hostHits.Load())
	}
	if len(tgCalls) != 3 || tgCalls[2] != "json:AgAC_LARGE" {
		t.Fatalf("unexpected tgCalls: %v", tgCalls)
	}

	// 3. HTML photo-host page (ibb.co style) resolves og:image -> downloads JPEG -> uploads & caches.
	pageURL := mediaHost.URL + "/page"
	m3, err := c.SendMedia(context.Background(), 1, "photo", pageURL, "<b>Страница</b>", kb, false)
	if err != nil || m3.MessageID != 10 {
		t.Fatalf("og:image SendMedia failed: err=%v msg=%+v", err, m3)
	}
	if c.cachedMediaID("photo", pageURL) != "AgAC_LARGE" {
		t.Fatalf("og:image page URL was not cached")
	}
}

func TestSafeMediaClientBlocksSSRF(t *testing.T) {
	blockedIPs := []string{
		"127.0.0.1", "10.0.0.1", "172.16.0.1", "192.168.1.1",
		"169.254.169.254", "100.64.0.1", "0.0.0.1", "::1", "fe80::1", "fc00::1",
	}
	for _, s := range blockedIPs {
		if isPublicIP(net.ParseIP(s)) {
			t.Fatalf("isPublicIP(%s) = true, want false", s)
		}
	}
	for _, s := range []string{"1.1.1.1", "8.8.8.8", "2606:4700:4700::1111"} {
		if !isPublicIP(net.ParseIP(s)) {
			t.Fatalf("isPublicIP(%s) = false, want true", s)
		}
	}

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(tinyJPEG)
	}))
	defer srv.Close()

	hc := newSafeMediaClient()
	if _, _, _, err := downloadURL(context.Background(), hc, srv.URL+"/x.jpg", maxMediaUploadBytes); err == nil {
		t.Fatal("safeMediaClient must block loopback 127.0.0.1")
	}
	if _, _, _, err := downloadURL(context.Background(), hc, "http://example.com/a.jpg", maxMediaUploadBytes); err == nil {
		t.Fatal("downloadURL must block plain http://")
	}
}

func TestSafeMediaClientHardeningAndForwardValidation(t *testing.T) {
	extraBlocked := []string{
		"64:ff9b::127.0.0.1",
		"64:ff9b:1::10.0.0.1",
		"2002:7f00:0001::1",
		"2001::1",
		"::ffff:127.0.0.1",
		"::ffff:169.254.169.254",
		"198.18.0.1",
		"240.0.0.1",
		"fec0::1",
	}
	for _, s := range extraBlocked {
		if isPublicIP(net.ParseIP(s)) {
			t.Fatalf("isPublicIP(%s) = true, want false", s)
		}
	}

	// Non-443 port must be blocked by newSafeMediaClient even on a public IP literal.
	hc := newSafeMediaClient()
	if _, _, _, err := downloadURL(context.Background(), hc, "https://1.1.1.1:8443/pic.jpg", maxMediaUploadBytes); err == nil {
		t.Fatal("expected non-443 port to be blocked")
	}

	// Filename sanitization prevents CRLF header injection and dangerous extensions.
	gotSan := sanitizeUploadFilename("evil\"\r\nX-Inject: 1.jpg", "media.jpg")
	if strings.ContainsAny(gotSan, "\r\n\"\\/") {
		t.Fatalf("unsafe upload filename: %q", gotSan)
	}
	gotName := mediaFilename("photo", "https://cdn.example/evil.php", "image/jpeg", "image/jpeg")
	if strings.ContainsAny(gotName, "\r\n\"\\/") || !strings.HasSuffix(gotName, ".jpg") {
		t.Fatalf("expected .jpg extension for photo, got %q", gotName)
	}

	// Spoofed image/jpeg header with non-image body must be rejected for photo upload.
	spoofHost := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("not actually an image payload"))
	}))
	defer spoofHost.Close()
	c := NewClient("http://127.0.0.1:1", "123456:SUPER_SECRET_BOT_TOKEN", nil)
	c.mediaHC = spoofHost.Client()
	if _, _, err := c.fetchMedia(context.Background(), "photo", spoofHost.URL+"/fake.jpg"); err == nil {
		t.Fatal("expected spoofed image/jpeg payload to be rejected")
	}

	// isFileIDError must not treat caption-length errors as stale file_id.
	if isFileIDError(&APIError{Code: 400, Description: "Bad Request: MEDIA_CAPTION_TOO_LONG"}) {
		t.Fatal("MEDIA_CAPTION_TOO_LONG must not be classified as a file_id error")
	}
	if !isFileIDError(&APIError{Code: 400, Description: "Bad Request: wrong file identifier/HTTP URL specified"}) {
		t.Fatal("wrong file identifier must be classified as a file_id error")
	}

	// Forward validates method name and never leaks bot token in errors.
	if _, _, err := c.Forward(context.Background(), "../sendMessage", "application/json", nil); err == nil {
		t.Fatal("expected path-traversal method to be rejected")
	}
	if _, _, err := c.Forward(context.Background(), "getMe", "application/json", nil); err == nil || strings.Contains(err.Error(), "SUPER_SECRET_BOT_TOKEN") {
		t.Fatalf("Forward error leaked bot token or unexpectedly succeeded: %v", err)
	}

	// PlainText must not strip text after literal '<'.
	if got := PlainText("<b>Price</b> < 100"); got != "Price < 100" {
		t.Fatalf("PlainText = %q, want %q", got, "Price < 100")
	}
}
