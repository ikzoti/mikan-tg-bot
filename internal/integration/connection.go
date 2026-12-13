// Package integration manages server-side SDK credentials and the reliable webhook inbox.
package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"mikanbot/internal/plus"
)

type Credentials struct {
	Base   string `json:"base"`
	Key    string `json:"key"`
	Secret string `json:"secret"`
}

type Connection struct {
	kv        *plus.KV
	mu        sync.RWMutex
	saveMu    sync.Mutex // serializes Save() without blocking Get()/RoundTrip() on network I/O
	value     Credentials
	loaded    bool
	transport *http.Transport
}

func New(kv *plus.KV, socket string) *Connection {
	dialer := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
	return &Connection{kv: kv, transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", socket)
		},
		MaxIdleConns:        16,
		MaxIdleConnsPerHost: 16,
		// Strictly below Node's keepAliveTimeout (65s) to prevent 60s==60s EOF races on POST.
		IdleConnTimeout:    45 * time.Second,
		DisableCompression: true,
	}}
}

func (c *Connection) Get(ctx context.Context) (Credentials, error) {
	c.mu.RLock()
	if c.loaded {
		v := c.value
		c.mu.RUnlock()
		return v, nil
	}
	c.mu.RUnlock()

	c.saveMu.Lock()
	defer c.saveMu.Unlock()
	return c.ensureLoaded(ctx)
}

func (c *Connection) ensureLoaded(ctx context.Context) (Credentials, error) {
	c.mu.RLock()
	if c.loaded {
		v := c.value
		c.mu.RUnlock()
		return v, nil
	}
	c.mu.RUnlock()

	var loaded Credentials
	data, _, err := c.kv.Get(ctx, "integration")
	if err == nil {
		err = json.Unmarshal(data, &loaded)
	}
	if err != nil && !errors.Is(err, plus.ErrNotFound) {
		return Credentials{}, err
	}
	c.mu.Lock()
	c.value = loaded
	c.loaded = true
	c.mu.Unlock()
	return loaded, nil
}

var secretPattern = regexp.MustCompile(`^whsec_[A-Za-z0-9_-]{16,128}$`)

func isBlockedPanelHost(host string) bool {
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	return addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified()
}

func (c *Connection) Save(ctx context.Context, edit Credentials) error {
	edit.Base = strings.TrimRight(strings.TrimSpace(edit.Base), "/")
	edit.Key = strings.TrimSpace(edit.Key)
	edit.Secret = strings.TrimSpace(edit.Secret)
	if edit.Base == "" && edit.Key == "" && edit.Secret == "" {
		return errors.New("укажите данные подключения или секрет вебхука")
	}

	c.saveMu.Lock()
	defer c.saveMu.Unlock()

	value, err := c.ensureLoaded(ctx)
	if err != nil {
		return err
	}
	if edit.Base != "" || edit.Key != "" {
		u, err := url.Parse(edit.Base)
		host := ""
		if err == nil {
			host = u.Hostname()
		}
		if len(edit.Base) > 512 || len(edit.Key) > 256 || err != nil || u.Scheme != "https" || host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
			!strings.HasSuffix(u.Path, "/api/v1") || !strings.HasPrefix(edit.Key, "mk_") || strings.ContainsAny(edit.Key, " \r\n\t") || isBlockedPanelHost(host) {
			return errors.New("введите HTTPS-адрес API до /api/v1 и ключ mk_…")
		}
		// Probe outside c.mu so ongoing Telegram/webhook traffic is never stalled by a slow host.
		checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(checkCtx, http.MethodPost, "http://sdk/bot/Config", strings.NewReader("[]"))
		req.Header.Set("X-Panel-URL", edit.Base)
		req.Header.Set("X-Panel-Key", edit.Key)
		req.Header.Set("X-SDK-Probe", "1")
		resp, err := c.transport.RoundTrip(req)
		if err != nil {
			return errors.New("процесс SDK недоступен")
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("панель не приняла адрес или ключ SDK (HTTP %d)", resp.StatusCode)
		}
		value.Base, value.Key = edit.Base, edit.Key
	}
	if edit.Secret != "" {
		if !secretPattern.MatchString(edit.Secret) {
			return errors.New("проверьте секрет вебхука (формат whsec_…)")
		}
		value.Secret = edit.Secret
	}
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if _, err = c.kv.Put(ctx, "integration", data, 0, 0); err != nil {
		return err
	}
	c.mu.Lock()
	c.value = value
	c.loaded = true
	c.mu.Unlock()
	return nil
}

func (c *Connection) Client() *http.Client {
	return &http.Client{Transport: c, Timeout: 2 * time.Minute}
}

func (c *Connection) RoundTrip(req *http.Request) (*http.Response, error) {
	v, err := c.Get(req.Context())
	if err != nil {
		return nil, err
	}
	if v.Key == "" {
		return nil, errors.New("укажите ключ SDK во вкладке «Настройки и диагностика»")
	}
	r := req.Clone(req.Context())
	r.Header.Del("Authorization")
	r.Header.Set("X-Panel-URL", v.Base)
	r.Header.Set("X-Panel-Key", v.Key)
	return c.transport.RoundTrip(r)
}
