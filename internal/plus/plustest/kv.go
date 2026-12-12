// Package plustest is an in-memory Panel API /kv stand-in for tests and pagedemo.
package plustest

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type entry struct {
	val     []byte
	ver     int64
	expires time.Time
}

// KV is the panel's /kv for one addon.
type KV struct {
	Token string

	mu   sync.Mutex
	vals map[string]entry
	Puts int
}

// NewKV serves the store under /panel/v2/kv; the URL to give the client is srv.URL+"/panel/v2".
func NewKV(token string) (*KV, *httptest.Server) {
	k := &KV{Token: token, vals: map[string]entry{}}
	return k, httptest.NewServer(k)
}

func (k *KV) live(key string) (entry, bool) {
	e, ok := k.vals[key]
	if !ok {
		return entry{}, false
	}
	if !e.expires.IsZero() && time.Now().After(e.expires) {
		delete(k.vals, key)
		return entry{}, false
	}
	return e, true
}

func (k *KV) Value(key string) []byte {
	k.mu.Lock()
	defer k.mu.Unlock()
	e, ok := k.live(key)
	if !ok {
		return nil
	}
	return e.val
}

func (k *KV) Set(key string, v []byte) {
	k.mu.Lock()
	defer k.mu.Unlock()
	prev := k.vals[key]
	k.vals[key] = entry{val: v, ver: prev.ver + 1}
}

func fail(w http.ResponseWriter, code int, c string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": c}})
}

func (k *KV) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+k.Token {
		fail(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if r.URL.Path == "/panel/v2/kv" && r.Method == http.MethodGet {
		prefix := r.URL.Query().Get("prefix")
		var keys []string
		for key := range k.vals {
			if _, ok := k.live(key); ok && strings.HasPrefix(key, prefix) {
				keys = append(keys, key)
			}
		}
		sort.Strings(keys)
		out := struct {
			Keys []map[string]any `json:"keys"`
			Next string           `json:"next"`
		}{Keys: []map[string]any{}}
		for _, key := range keys {
			out.Keys = append(out.Keys, map[string]any{"key": key, "version": k.vals[key].ver})
		}
		_ = json.NewEncoder(w).Encode(out)
		return
	}
	key, ok := strings.CutPrefix(r.URL.Path, "/panel/v2/kv/")
	if !ok || key == "" {
		fail(w, http.StatusNotFound, "not_found")
		return
	}
	e, live := k.live(key)
	switch r.Method {
	case http.MethodGet:
		if !live {
			fail(w, http.StatusNotFound, "not_found")
			return
		}
		w.Header().Set("ETag", `"`+strconv.FormatInt(e.ver, 10)+`"`)
		_, _ = w.Write(e.val)
	case http.MethodPut:
		body, _ := io.ReadAll(r.Body)
		if m := r.Header.Get("If-Match"); m != "" {
			want, _ := strconv.ParseInt(strings.Trim(m, `"`), 10, 64)
			if !live || e.ver != want {
				fail(w, http.StatusConflict, "conflict")
				return
			}
		}
		if r.URL.Query().Get("if_absent") == "1" && live {
			fail(w, http.StatusConflict, "conflict")
			return
		}
		var exp time.Time
		if ttlStr := r.URL.Query().Get("ttl"); ttlStr != "" {
			if sec, err := strconv.ParseInt(ttlStr, 10, 64); err == nil && sec > 0 {
				exp = time.Now().Add(time.Duration(sec) * time.Second)
			}
		}
		ver := e.ver + 1
		k.vals[key] = entry{val: body, ver: ver, expires: exp}
		k.Puts++
		w.Header().Set("ETag", `"`+strconv.FormatInt(ver, 10)+`"`)
		_ = json.NewEncoder(w).Encode(map[string]int64{"version": ver})
	case http.MethodDelete:
		delete(k.vals, key)
		w.WriteHeader(http.StatusNoContent)
	default:
		fail(w, http.StatusMethodNotAllowed, "method")
	}
}
