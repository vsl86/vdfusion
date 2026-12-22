package api

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func newAuthTestServer(t *testing.T) (*Server, http.Handler, *AccessKeys) {
	t.Helper()
	ak, err := LoadOrCreateAccessKeys(filepath.Join(t.TempDir(), "server_key"))
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{keys: ak}
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	return s, s.accessKeyMiddleware(ok), ak
}

func do(h http.Handler, method, target, bearer string) int {
	r := httptest.NewRequest(method, target, nil)
	r.RemoteAddr = "192.0.2.10:5555"
	if bearer != "" {
		r.Header.Set("Authorization", "Bearer "+bearer)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code
}

func TestAccessKeyWordListIsUnique(t *testing.T) {
	seen := map[string]bool{}
	for _, w := range accessKeyWordList {
		if seen[w] {
			t.Errorf("duplicate word %q", w)
		}
		seen[w] = true
		if w == "" || strings.ContainsAny(w, "- ") {
			t.Errorf("bad word %q", w)
		}
	}
	if len(accessKeyWordList) < 200 {
		t.Errorf("word list too small: %d", len(accessKeyWordList))
	}
}

func TestGeneratedKeyHasThreeWords(t *testing.T) {
	k, err := generateAccessKey()
	if err != nil {
		t.Fatal(err)
	}
	if n := len(strings.Split(k, "-")); n != accessKeyWords {
		t.Errorf("key %q has %d words", k, n)
	}
}

func TestMiddlewareEnforcesKey(t *testing.T) {
	_, h, ak := newAuthTestServer(t)
	key := ak.Key()

	if c := do(h, "GET", "/", ""); c != 200 {
		t.Errorf("static assets must stay public, got %d", c)
	}
	if c := do(h, "GET", "/api/settings", ""); c != 401 {
		t.Errorf("no key: want 401, got %d", c)
	}
	if c := do(h, "GET", "/ws", ""); c != 401 {
		t.Errorf("ws without key: want 401, got %d", c)
	}
	if c := do(h, "GET", "/api/settings", "wrong-wrong-wrong"); c != 401 {
		t.Errorf("wrong key: want 401, got %d", c)
	}
	if c := do(h, "GET", "/api/settings", key); c != 200 {
		t.Errorf("bearer key: want 200, got %d", c)
	}
	if c := do(h, "GET", "/api/files/stream?path=x&key="+key, ""); c != 200 {
		t.Errorf("query key: want 200, got %d", c)
	}
	if c := do(h, "OPTIONS", "/api/settings", ""); c != 200 {
		t.Errorf("CORS preflight must pass, got %d", c)
	}
}

func TestRotateInvalidatesOldKey(t *testing.T) {
	_, h, ak := newAuthTestServer(t)
	old := ak.Key()
	nk, err := ak.Rotate()
	if err != nil {
		t.Fatal(err)
	}
	if nk == old {
		t.Fatal("rotate returned the same key")
	}
	if c := do(h, "GET", "/api/settings", old); c != 401 {
		t.Errorf("old key after rotate: want 401, got %d", c)
	}
	if c := do(h, "GET", "/api/settings", nk); c != 200 {
		t.Errorf("new key: want 200, got %d", c)
	}
}

func TestKeyPersistsAcrossLoads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server_key")
	a, err := LoadOrCreateAccessKeys(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := LoadOrCreateAccessKeys(path)
	if err != nil {
		t.Fatal(err)
	}
	if a.Key() != b.Key() {
		t.Errorf("key changed across restart: %q vs %q", a.Key(), b.Key())
	}
}

func TestRepeatedFailuresBlockClient(t *testing.T) {
	_, h, ak := newAuthTestServer(t)
	for i := 0; i < maxAuthFailures; i++ {
		do(h, "GET", "/api/settings", "nope-nope-nope")
	}
	if c := do(h, "GET", "/api/settings", ak.Key()); c != 429 {
		t.Errorf("blocked client with correct key: want 429, got %d", c)
	}
}

func TestRedactKey(t *testing.T) {
	got := redactKey("/api/files/stream?path=%2Fa.mp4&key=amber-river-tiger&x=1")
	if strings.Contains(got, "amber") || !strings.Contains(got, "key=REDACTED&x=1") {
		t.Errorf("key not redacted: %s", got)
	}
}
