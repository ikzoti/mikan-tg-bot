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
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	maxMediaCacheEntries = 256
	maxMediaFailEntries  = 256
	mediaFailCacheTTL    = 45 * time.Second
	maxMediaUploadBytes  = 10 << 20   // 10 MiB general upload cap (fits 96 MiB GOMEMLIMIT)
	maxPhotoUploadBytes  = 10_000_000 // Telegram Bot API photo limit is 10 MB (10,000,000 bytes)
	maxHTMLPeekBytes     = 256 << 10
	mediaFetchTimeout    = 25 * time.Second
	maxMediaRedirects    = 3
)

type mediaCall struct {
	done     chan struct{}
	data     []byte
	filename string
	err      error
}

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

// isFileIDError reports whether Telegram rejected a cached file_id itself (as opposed to caption/size errors).
func isFileIDError(err error) bool {
	var ae *APIError
	if !errors.As(err, &ae) || ae.Code != 400 {
		return false
	}
	d := strings.ToLower(ae.Description)
	return strings.Contains(d, "wrong file identifier") || strings.Contains(d, "wrong remote file identifier")
}

// SendMedia posts photo/video/animation/document by URL or Telegram file_id.
// For HTTPS URLs:
//   - caches Telegram file_id in memory so repeat sends never hit external hosts;
//   - coalesces concurrent downloads (singleflight) and caches recent download failures so
//     dead external hosts cannot starve outbox workers during broadcasts;
//   - when Telegram fails to fetch the external URL (e.g. slow/throttled image host or HTML page
//     with og:image), safely downloads the file on the bot server (SSRF-protected) and uploads it
//     directly to Telegram via multipart, then caches the returned permanent file_id.
func (c *Client) SendMedia(ctx context.Context, chat int64, kind, source, caption string, kb *Keyboard, silent bool) (Message, error) {
	method := mediaMethods[kind]
	if method == "" {
		return Message{}, errors.New("unsupported media type")
	}
	source = strings.TrimSpace(source)
	isURL := isHTTPSURL(source)
	if isURL {
		if cached := c.cachedMediaID(kind, source); cached != "" {
			m, err := c.sendMediaJSON(ctx, chat, kind, method, cached, caption, kb, silent)
			if err == nil {
				return m, nil
			}
			if !isFileIDError(err) {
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
	// If another worker already populated the cache while sendMediaJSON was in flight, use it.
	if cached := c.cachedMediaID(kind, source); cached != "" {
		if m2, err2 := c.sendMediaJSON(ctx, chat, kind, method, cached, caption, kb, silent); err2 == nil {
			return m2, nil
		}
	}
	// Short negative cache prevents broadcasts from stalling all workers for 25s per recipient on dead URLs.
	if c.isMediaFetchFailed(kind, source) {
		return Message{}, err
	}

	// Telegram failed to fetch the external URL: download safely (coalesced) and upload via multipart.
	data, filename, dlErr := c.fetchMediaShared(ctx, kind, source)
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
	name = sanitizeUploadFilename(name, "file.bin")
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
		return Message{}, unreachable(parent, err)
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
	key := kind + "\x00" + source
	c.mediaMu.Lock()
	defer c.mediaMu.Unlock()
	if c.mediaIDs == nil {
		c.mediaIDs = make(map[string]string, 16)
	}
	if _, exists := c.mediaIDs[key]; !exists && len(c.mediaIDs) >= maxMediaCacheEntries {
		for k := range c.mediaIDs {
			delete(c.mediaIDs, k)
			break
		}
	}
	c.mediaIDs[key] = fileID
	delete(c.mediaFails, key)
}

func (c *Client) evictMediaID(kind, source string) {
	c.mediaMu.Lock()
	defer c.mediaMu.Unlock()
	delete(c.mediaIDs, kind+"\x00"+source)
}

func (c *Client) isMediaFetchFailed(kind, source string) bool {
	key := kind + "\x00" + source
	now := time.Now()
	c.mediaMu.Lock()
	defer c.mediaMu.Unlock()
	until, ok := c.mediaFails[key]
	if !ok {
		return false
	}
	if now.After(until) {
		delete(c.mediaFails, key)
		return false
	}
	return true
}

func (c *Client) recordMediaFetchFail(kind, source string) {
	key := kind + "\x00" + source
	now := time.Now()
	c.mediaMu.Lock()
	defer c.mediaMu.Unlock()
	if c.mediaFails == nil {
		c.mediaFails = make(map[string]time.Time, 8)
	}
	if len(c.mediaFails) >= maxMediaFailEntries {
		for k, u := range c.mediaFails {
			if now.After(u) {
				delete(c.mediaFails, k)
			}
		}
		if len(c.mediaFails) >= maxMediaFailEntries {
			for k := range c.mediaFails {
				delete(c.mediaFails, k)
				break
			}
		}
	}
	c.mediaFails[key] = now.Add(mediaFailCacheTTL)
}

func (c *Client) fetchMediaShared(ctx context.Context, kind, rawURL string) ([]byte, string, error) {
	key := kind + "\x00" + rawURL
	c.mediaMu.Lock()
	if c.mediaFlight == nil {
		c.mediaFlight = make(map[string]*mediaCall, 4)
	}
	if call, ok := c.mediaFlight[key]; ok {
		c.mediaMu.Unlock()
		select {
		case <-call.done:
			return call.data, call.filename, call.err
		case <-ctx.Done():
			return nil, "", ctx.Err()
		}
	}
	call := &mediaCall{done: make(chan struct{})}
	c.mediaFlight[key] = call
	c.mediaMu.Unlock()

	data, filename, err := c.fetchMedia(ctx, kind, rawURL)
	call.data, call.filename, call.err = data, filename, err
	if err != nil && ctx.Err() == nil {
		c.recordMediaFetchFail(kind, rawURL)
	}

	c.mediaMu.Lock()
	delete(c.mediaFlight, key)
	c.mediaMu.Unlock()
	close(call.done)
	return data, filename, err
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

	limit := int64(maxMediaUploadBytes)
	if kind == "photo" {
		limit = maxPhotoUploadBytes
	}

	hc := c.mediaClient()
	data, ct, finalURL, err := downloadURL(fctx, hc, rawURL, limit)
	if err != nil {
		return nil, "", err
	}
	// If the admin pasted a photo-hosting web page (e.g. ImgBB ibb.co/...), resolve og:image once.
	if kind == "photo" && isHTMLContent(ct, data) {
		ogURL := extractOGImage(data)
		data = nil // release HTML buffer before downloading the image
		if !isHTTPSURL(ogURL) || ogURL == rawURL {
			return nil, "", errors.New("html page has no valid https og:image")
		}
		data, ct, finalURL, err = downloadURL(fctx, hc, ogURL, limit)
		if err != nil {
			return nil, "", err
		}
	}
	if len(data) == 0 {
		return nil, "", errors.New("empty media payload")
	}
	detected := strings.ToLower(http.DetectContentType(data))
	if kind == "photo" && !isAllowedPhotoMIME(detected) {
		return nil, "", fmt.Errorf("unexpected photo content-type %q (sniffed %q)", ct, detected)
	}
	if kind != "document" && isHTMLContent(ct, data) {
		return nil, "", errors.New("html response is not valid media")
	}
	return data, mediaFilename(kind, finalURL, ct, detected), nil
}

func isAllowedPhotoMIME(detected string) bool {
	mt, _, _ := mime.ParseMediaType(detected)
	switch strings.ToLower(mt) {
	case "image/jpeg", "image/png", "image/webp", "image/gif":
		return true
	}
	return false
}

func downloadURL(ctx context.Context, hc *http.Client, rawURL string, maxBytes int64) ([]byte, string, string, error) {
	rawURL = strings.TrimSpace(rawURL)
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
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
	// Sniff the first 512 bytes so disguised HTML (e.g. application/octet-stream) is capped at maxHTMLPeekBytes.
	var peekBuf [512]byte
	n, peekErr := io.ReadFull(resp.Body, peekBuf[:])
	if peekErr != nil && !errors.Is(peekErr, io.EOF) && !errors.Is(peekErr, io.ErrUnexpectedEOF) {
		return nil, "", "", peekErr
	}
	head := peekBuf[:n]
	if isHTMLContent(ct, head) {
		limit = min(limit, maxHTMLPeekBytes)
	}
	if int64(len(head)) > limit {
		return nil, "", "", errors.New("media file too large")
	}
	var data []byte
	if errors.Is(peekErr, io.EOF) || errors.Is(peekErr, io.ErrUnexpectedEOF) {
		data = append([]byte(nil), head...)
	} else {
		rem := limit - int64(len(head))
		rest, err := io.ReadAll(io.LimitReader(resp.Body, rem+1))
		if err != nil {
			return nil, "", "", err
		}
		if int64(len(rest)) > rem {
			return nil, "", "", errors.New("media file too large")
		}
		data = make([]byte, len(head)+len(rest))
		copy(data, head)
		copy(data[len(head):], rest)
	}
	finalURL := rawURL
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	return data, ct, finalURL, nil
}

var blockedMediaPrefixes = mustParsePrefixes(
	// IPv4 special-purpose / non-public (RFC 6890, RFC 6598, RFC 2544)
	"0.0.0.0/8",
	"10.0.0.0/8",
	"100.64.0.0/10",
	"127.0.0.0/8",
	"169.254.0.0/16",
	"172.16.0.0/12",
	"192.0.0.0/24",
	"192.0.2.0/24",
	"192.168.0.0/16",
	"198.18.0.0/15",
	"198.51.100.0/24",
	"203.0.113.0/24",
	"224.0.0.0/4",
	"240.0.0.0/4",
	// IPv6 special-purpose, translation (NAT64, 6to4, Teredo, IPv4-translated), reserved
	"::/96",
	"::ffff:0:0:0/96",
	"64:ff9b::/96",
	"64:ff9b:1::/48",
	"100::/64",
	"2001::/32",
	"2001:2::/48",
	"2001:db8::/32",
	"2002::/16",
	"fc00::/7",
	"fe80::/10",
	"fec0::/10",
	"ff00::/8",
)

func mustParsePrefixes(cidrs ...string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(cidrs))
	for _, s := range cidrs {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}

func newSafeMediaClient() *http.Client {
	dialer := &net.Dialer{Timeout: 4 * time.Second, KeepAlive: 30 * time.Second}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			if port != "443" {
				return nil, errors.New("non-443 media port blocked")
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, fmt.Errorf("resolve %s: %w", host, err)
			}
			if len(ips) == 0 {
				return nil, fmt.Errorf("resolve %s: no addresses", host)
			}
			var v4, v6 []net.IP
			for _, ip := range ips {
				if !isPublicIP(ip.IP) {
					return nil, errors.New("non-public media host blocked")
				}
				if ip4 := ip.IP.To4(); ip4 != nil {
					v4 = append(v4, ip4)
				} else {
					v6 = append(v6, ip.IP)
				}
			}
			// Prefer IPv4 first so IPv4-only hosts do not burn the timeout on blackholed AAAA records.
			ordered := append(v4, v6...)
			var lastErr error
			for _, ip := range ordered {
				conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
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
			if req.URL.Scheme != "https" || req.URL.Hostname() == "" || req.URL.User != nil {
				return errors.New("unsafe redirect scheme")
			}
			if p := req.URL.Port(); p != "" && p != "443" {
				return errors.New("unsafe redirect port")
			}
			return nil
		},
	}
}

func isPublicIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	addr = addr.Unmap()
	if !addr.IsValid() || !addr.IsGlobalUnicast() || addr.IsPrivate() ||
		addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() || addr.IsUnspecified() || addr.IsInterfaceLocalMulticast() {
		return false
	}
	for _, p := range blockedMediaPrefixes {
		if p.Contains(addr) {
			return false
		}
	}
	return true
}

func isHTTPSURL(s string) bool {
	u, err := url.Parse(strings.TrimSpace(s))
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil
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
	peek := htmlBytes[:min(len(htmlBytes), maxHTMLPeekBytes)]
	var twitterFallback string
	for _, tagBytes := range metaTagRe.FindAll(peek, 64) {
		var key, val string
		for _, m := range metaAttrRe.FindAllSubmatch(tagBytes, -1) {
			attr := strings.ToLower(string(m[1]))
			v := string(m[2])
			if v == "" {
				v = string(m[3])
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

func sanitizeUploadFilename(name, fallback string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return fallback
	}
	var b strings.Builder
	b.Grow(min(len(name), 64))
	for i := 0; i < len(name) && b.Len() < 64; i++ {
		c := name[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-' {
			b.WriteByte(c)
		}
	}
	out := strings.Trim(b.String(), ".")
	if out == "" {
		return fallback
	}
	return out
}

func mimeExt(ct, detected string) string {
	for _, c := range []string{detected, ct} {
		mt, _, _ := mime.ParseMediaType(c)
		switch strings.ToLower(mt) {
		case "image/jpeg":
			return ".jpg"
		case "image/png":
			return ".png"
		case "image/webp":
			return ".webp"
		case "image/gif":
			return ".gif"
		case "video/mp4":
			return ".mp4"
		case "application/pdf":
			return ".pdf"
		}
	}
	return ""
}

func mediaFilename(kind, rawURL, ct, detected string) string {
	ext := mimeExt(ct, detected)
	defaultName := "file.bin"
	switch kind {
	case "photo":
		defaultName = "media.jpg"
	case "video":
		defaultName = "media.mp4"
	case "animation":
		defaultName = "media.gif"
	}
	if ext != "" {
		defaultName = "media" + ext
		if kind == "document" && ext == ".pdf" {
			defaultName = "document.pdf"
		}
	}
	if u, err := url.Parse(rawURL); err == nil {
		base := sanitizeUploadFilename(path.Base(u.Path), "")
		if base != "" {
			baseExt := strings.ToLower(path.Ext(base))
			if kind == "document" {
				if len(baseExt) >= 2 && len(baseExt) <= 6 {
					return base
				}
			} else if ext != "" {
				// For photo/video/animation, ensure extension matches sniffed MIME (avoids .php/.html).
				stem := strings.TrimSuffix(base, path.Ext(base))
				stem = sanitizeUploadFilename(stem, "media")
				return stem + ext
			}
		}
	}
	return defaultName
}
