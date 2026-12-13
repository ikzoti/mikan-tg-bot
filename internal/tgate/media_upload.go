package tgate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	maxMediaCacheEntries = 256
	maxMediaUploadBytes  = 10 << 20 // 10 MiB cap (fits Telegram photo limit and 96 MiB GOMEMLIMIT)
	maxHTMLPeekBytes     = 256 << 10
	mediaFetchTimeout    = 25 * time.Second
	maxMediaRedirects    = 3
)

var mediaMethods = map[string]string{
	"photo":     "sendPhoto",
	"video":     "sendVideo",
	"animation": "sendAnimation",
	"document":  "sendDocument",
}

// MediaFileID returns the Telegram file_id from a sent media message, or "" if absent.
func (m Message) MediaFileID(kind string) string {
	switch kind {
	case "photo":
		if len(m.Photo) > 0 {
			return m.Photo[len(m.Photo)-1].FileID
		}
	case "video":
		if m.Video != nil {
			return m.Video.FileID
		}
	case "animation":
		if m.Animation != nil {
			return m.Animation.FileID
		}
	case "document":
		if m.Document != nil {
			return m.Document.FileID
		}
	}
	return ""
}

// IsMediaFetchError reports whether Telegram returned a 400 error specifically because
// Telegram's servers failed to download or parse an external media HTTP URL.
func IsMediaFetchError(err error) bool {
	var ae *APIError
	if !errors.As(err, &ae) || ae.Code != 400 {
		return false
	}
	d := strings.ToLower(ae.Description)
	for _, s := range []string{
		"failed to get http url content",
		"wrong type of the web page content",
		"webpage_curl_failed",
		"webpage_media_empty",
		"wrong http url",
		"invalid file http url",
	} {
		if strings.Contains(d, s) {
			return true
		}
	}
	return false
}

// SendMedia posts photo/video/animation/document by URL or Telegram file_id.
// For HTTPS URLs:
//   - caches Telegram file_id in memory so repeat sends never hit external hosts;
//   - when Telegram fails to fetch the external URL (e.g. slow/throttled image host or HTML page
//     with og:image), safely downloads the file on the bot server (SSRF-protected) and uploads it
//     directly to Telegram via multipart, then caches the returned permanent file_id.
func (c *Client) SendMedia(ctx context.Context, chat int64, kind, source, caption string, kb *Keyboard, silent bool) (Message, error) {
	method := mediaMethods[kind]
	if method == "" {
		return Message{}, errors.New("unsupported media type")
	}
	isURL := isHTTPSURL(source)
	if isURL {
		if cached := c.cachedMediaID(kind, source); cached != "" {
			m, err := c.sendMediaJSON(ctx, chat, kind, method, cached, caption, kb, silent)
			if err == nil {
				return m, nil
			}
			if !IsMediaError(err) {
				return Message{}, err
			}
			c.evictMediaID(kind, source)
		}
	}

	m, err := c.sendMediaJSON(ctx, chat, kind, method, source, caption, kb, silent)
	if err == nil {
		if isURL {
			if fid := m.MediaFileID(kind); fid != "" {
				c.cacheMediaID(kind, source, fid)
			}
		}
		return m, nil
	}
	if !isURL || !IsMediaFetchError(err) {
		return Message{}, err
	}

	// Telegram failed to fetch the external URL: download safely and upload via multipart.
	data, filename, dlErr := c.fetchMedia(ctx, kind, source)
	if dlErr != nil {
		return Message{}, err
	}
	uploaded, upErr := c.uploadMediaWithLook(ctx, chat, kind, method, filename, data, caption, kb, silent)
	if upErr != nil {
		return Message{}, upErr
	}
	if fid := uploaded.MediaFileID(kind); fid != "" {
		c.cacheMediaID(kind, source, fid)
	}
	return uploaded, nil
}

func (c *Client) sendMediaJSON(ctx context.Context, chat int64, kind, method, source, caption string, kb *Keyboard, silent bool) (Message, error) {
	var m Message
	in := map[string]any{"chat_id": chat, kind: source, "caption": caption, "parse_mode": "HTML"}
	if silent {
		in["disable_notification"] = true
	}
	if kb != nil {
		in["reply_markup"] = kb
	}
	err := c.call(ctx, method, in, &m)
	if unparsable(err) {
		delete(in, "parse_mode")
		in["caption"] = PlainText(caption)
		err = c.call(ctx, method, in, &m)
	}
	return m, err
}

func (c *Client) uploadMediaWithLook(ctx context.Context, chat int64, kind, method, filename string, data []byte, caption string, kb *Keyboard, silent bool) (Message, error) {
	send := func(capText, parseMode string) (Message, error) {
		in := map[string]any{"chat_id": chat}
		if capText != "" {
			in["caption"] = capText
		}
		if parseMode != "" {
			in["parse_mode"] = parseMode
		}
		if silent {
			in["disable_notification"] = true
		}
		if kb != nil {
			in["reply_markup"] = kb
		}
		var message Message
		err := c.sendWithLook(method, in, func(body []byte) error {
			var fields struct {
				ChatID              int64           `json:"chat_id"`
				Caption             string          `json:"caption"`
				ParseMode           string          `json:"parse_mode"`
				DisableNotification bool            `json:"disable_notification"`
				Markup              json.RawMessage `json:"reply_markup"`
			}
			if err := json.Unmarshal(body, &fields); err != nil {
				return err
			}
			var err error
			message, err = c.uploadMediaMultipart(ctx, fields.ChatID, method, kind, filename, data, fields.Caption, fields.ParseMode, fields.Markup, fields.DisableNotification)
			return err
		})
		return message, err
	}
	m, err := send(caption, "HTML")
	if unparsable(err) {
		m, err = send(PlainText(caption), "")
	}
	return m, err
}

func (c *Client) uploadMediaMultipart(parent context.Context, chat int64, method, field, name string, data []byte, caption, parseMode string, markup json.RawMessage, silent bool) (Message, error) {
	if int64(len(data)) > MaxDocument {
		return Message{}, fmt.Errorf("a file of %d bytes is over the %d a bot may send", len(data), MaxDocument)
	}
	var head bytes.Buffer
	w := multipart.NewWriter(&head)
	_ = w.WriteField("chat_id", strconv.FormatInt(chat, 10))
	if caption != "" {
		_ = w.WriteField("caption", caption)
	}
	if parseMode != "" {
		_ = w.WriteField("parse_mode", parseMode)
	}
	if silent {
		_ = w.WriteField("disable_notification", "true")
	}
	if len(markup) > 0 {
		_ = w.WriteField("reply_markup", string(markup))
	}
	if _, err := w.CreateFormFile(field, name); err != nil {
		return Message{}, err
	}
	prefix := append([]byte(nil), head.Bytes()...)
	head.Reset()
	if err := w.Close(); err != nil {
		return Message{}, err
	}
	trailer := head.Bytes()
	ctx, cancel := context.WithTimeout(parent, documentTimeout)
	defer cancel()
	body := io.MultiReader(bytes.NewReader(prefix), bytes.NewReader(data), bytes.NewReader(trailer))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/bot"+c.token+"/"+method, body)
	if err != nil {
		return Message{}, err
	}
	req.ContentLength = int64(len(prefix)) + int64(len(data)) + int64(len(trailer))
	req.Header.Set("Content-Type", w.FormDataContentType())
	if p := priorityOf(parent); p != "" {
		req.Header.Set("X-Mikan-Priority", p)
	}
	var m Message
	err = c.do(parent, req, &m)
	return m, err
}

func (c *Client) cachedMediaID(kind, source string) string {
	c.mediaMu.Lock()
	defer c.mediaMu.Unlock()
	if c.mediaIDs == nil {
		return ""
	}
	return c.mediaIDs[kind+"\x00"+source]
}

func (c *Client) cacheMediaID(kind, source, fileID string) {
	if fileID == "" {
		return
	}
	c.mediaMu.Lock()
	defer c.mediaMu.Unlock()
	if c.mediaIDs == nil {
		c.mediaIDs = make(map[string]string, 16)
	}
	if len(c.mediaIDs) >= maxMediaCacheEntries {
		clear(c.mediaIDs)
	}
	c.mediaIDs[kind+"\x00"+source] = fileID
}

func (c *Client) evictMediaID(kind, source string) {
	c.mediaMu.Lock()
	defer c.mediaMu.Unlock()
	delete(c.mediaIDs, kind+"\x00"+source)
}

func (c *Client) acquireMediaSlot(ctx context.Context) (func(), error) {
	c.mediaMu.Lock()
	if c.mediaSem == nil {
		c.mediaSem = make(chan struct{}, 2)
	}
	sem := c.mediaSem
	c.mediaMu.Unlock()
	select {
	case sem <- struct{}{}:
		return func() { <-sem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *Client) mediaClient() *http.Client {
	c.mediaMu.Lock()
	defer c.mediaMu.Unlock()
	if c.mediaHC == nil {
		c.mediaHC = newSafeMediaClient()
	}
	return c.mediaHC
}

func (c *Client) fetchMedia(ctx context.Context, kind, rawURL string) ([]byte, string, error) {
	release, err := c.acquireMediaSlot(ctx)
	if err != nil {
		return nil, "", err
	}
	defer release()

	fctx, cancel := context.WithTimeout(ctx, mediaFetchTimeout)
	defer cancel()

	hc := c.mediaClient()
	data, ct, finalURL, err := downloadURL(fctx, hc, rawURL, maxMediaUploadBytes)
	if err != nil {
		return nil, "", err
	}
	// If the admin pasted a photo-hosting web page (e.g. ImgBB ibb.co/...), resolve og:image once.
	if kind == "photo" && isHTMLContent(ct, data) {
		ogURL := extractOGImage(data)
		if !isHTTPSURL(ogURL) || ogURL == rawURL {
			return nil, "", errors.New("html page has no valid https og:image")
		}
		data, ct, finalURL, err = downloadURL(fctx, hc, ogURL, maxMediaUploadBytes)
		if err != nil {
			return nil, "", err
		}
	}
	if len(data) == 0 {
		return nil, "", errors.New("empty media payload")
	}
	detected := strings.ToLower(http.DetectContentType(data))
	ctLow := strings.ToLower(ct)
	if kind == "photo" && !strings.HasPrefix(ctLow, "image/") && !strings.HasPrefix(detected, "image/") {
		return nil, "", fmt.Errorf("unexpected photo content-type %q", ct)
	}
	if kind != "document" && isHTMLContent(ct, data) {
		return nil, "", errors.New("html response is not valid media")
	}
	return data, mediaFilename(kind, finalURL, ct, detected), nil
}

func downloadURL(ctx context.Context, hc *http.Client, rawURL string, maxBytes int64) ([]byte, string, string, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return nil, "", "", errors.New("invalid media url")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; MikanBot/1.0)")
	req.Header.Set("Accept", "image/*,video/*,*/*;q=0.8")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, "", "", fmt.Errorf("http %d", resp.StatusCode)
	}
	ct := resp.Header.Get("Content-Type")
	limit := maxBytes
	if strings.Contains(strings.ToLower(ct), "text/html") {
		limit = min(limit, maxHTMLPeekBytes)
	}
	if resp.ContentLength > limit {
		return nil, "", "", errors.New("media file too large")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, "", "", err
	}
	if int64(len(data)) > limit {
		return nil, "", "", errors.New("media file too large")
	}
	finalURL := rawURL
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	return data, ct, finalURL, nil
}

func newSafeMediaClient() *http.Client {
	dialer := &net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil || len(ips) == 0 {
				return nil, fmt.Errorf("resolve %s: %w", host, err)
			}
			for _, ip := range ips {
				if !isPublicIP(ip.IP) {
					return nil, errors.New("non-public media host blocked")
				}
			}
			// Dial the validated IP directly to prevent DNS rebinding.
			var lastErr error
			for _, ip := range ips {
				conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
				if err == nil {
					return conn, nil
				}
				lastErr = err
			}
			return nil, lastErr
		},
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: 12 * time.Second,
		IdleConnTimeout:       30 * time.Second,
		MaxIdleConns:          4,
		ForceAttemptHTTP2:     true,
	}
	return &http.Client{
		Transport: tr,
		Timeout:   mediaFetchTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxMediaRedirects {
				return errors.New("too many redirects")
			}
			if req.URL.Scheme != "https" || req.URL.User != nil {
				return errors.New("unsafe redirect scheme")
			}
			return nil
		},
	}
}

func isPublicIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip4 := ip.To4(); ip4 != nil {
		ip = ip4
		// Block RFC 6598 CGNAT (100.64.0.0/10) and RFC 1122 "this network" (0.0.0.0/8).
		if ip[0] == 0 || (ip[0] == 100 && ip[1]&0xC0 == 64) {
			return false
		}
	}
	return ip.IsGlobalUnicast() && !ip.IsPrivate() && !ip.IsLoopback() &&
		!ip.IsLinkLocalUnicast() && !ip.IsLinkLocalMulticast() && !ip.IsMulticast() && !ip.IsUnspecified()
}

func isHTTPSURL(s string) bool {
	u, err := url.Parse(strings.TrimSpace(s))
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil
}

func isHTMLContent(ct string, data []byte) bool {
	if strings.Contains(strings.ToLower(ct), "text/html") {
		return true
	}
	head := strings.ToLower(strings.TrimSpace(string(data[:min(len(data), 512)])))
	return strings.HasPrefix(head, "<!doctype html") || strings.HasPrefix(head, "<html")
}

var (
	metaTagRe  = regexp.MustCompile(`(?is)<meta\b[^>]*>`)
	metaAttrRe = regexp.MustCompile(`(?i)\b(property|name|content)\s*=\s*(?:"([^"]*)"|'([^']*)')`)
)

func extractOGImage(htmlBytes []byte) string {
	var twitterFallback string
	for _, tag := range metaTagRe.FindAllString(string(htmlBytes), 64) {
		var key, val string
		for _, m := range metaAttrRe.FindAllStringSubmatch(tag, -1) {
			attr := strings.ToLower(m[1])
			v := m[2]
			if v == "" {
				v = m[3]
			}
			switch attr {
			case "property", "name":
				key = strings.ToLower(strings.TrimSpace(v))
			case "content":
				val = strings.TrimSpace(html.UnescapeString(v))
			}
		}
		if val == "" {
			continue
		}
		switch key {
		case "og:image", "og:image:secure_url":
			if isHTTPSURL(val) {
				return val
			}
		case "twitter:image":
			if twitterFallback == "" && isHTTPSURL(val) {
				twitterFallback = val
			}
		}
	}
	return twitterFallback
}

func mediaFilename(kind, rawURL, ct, detected string) string {
	if u, err := url.Parse(rawURL); err == nil {
		base := path.Base(u.Path)
		if ext := strings.ToLower(path.Ext(base)); len(ext) >= 2 && len(ext) <= 6 && !strings.ContainsAny(base, `/\`) && base != "." && base != "/" {
			return base
		}
	}
	for _, c := range []string{ct, detected} {
		mt, _, _ := mime.ParseMediaType(c)
		switch strings.ToLower(mt) {
		case "image/jpeg":
			return "media.jpg"
		case "image/png":
			return "media.png"
		case "image/webp":
			return "media.webp"
		case "image/gif":
			return "media.gif"
		case "video/mp4":
			return "media.mp4"
		case "application/pdf":
			return "document.pdf"
		}
	}
	switch kind {
	case "photo":
		return "media.jpg"
	case "video":
		return "media.mp4"
	case "animation":
		return "media.gif"
	default:
		return "file.bin"
	}
}
