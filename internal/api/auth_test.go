package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func newAuthTestServer(t *testing.T) (http.Handler, *AccessKeys) {
	t.Helper()
	ak, err := LoadAccessKeys(filepath.Join(t.TempDir(), "server_key"))
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{keys: ak}
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	return s.accessKeyMiddleware(ok), ak
}

func send(h http.Handler, method, target, bearer string) int {
	r := httptest.NewRequest(method, target, nil)
	r.RemoteAddr = "192.0.2.10:5555"
	if bearer != "" {
		r.Header.Set("Authorization", "Bearer "+bearer)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code
}

func TestFreshInstallUsesDefaultKey(t *testing.T) {
	_, ak := newAuthTestServer(t)
	if ak.Key() != DefaultAccessKey || !ak.IsDefault() {
		t.Fatalf("fresh install key = %q, want default", ak.Key())
	}
}

func TestMiddlewareEnforcesKey(t *testing.T) {
	h, _ := newAuthTestServer(t)

	if c := send(h, "GET", "/", ""); c != 200 {
		t.Errorf("static assets must stay public, got %d", c)
	}
	if c := send(h, "GET", "/api/settings", ""); c != 401 {
		t.Errorf("no key: want 401, got %d", c)
	}
	if c := send(h, "GET", "/api/settings", "wrong"); c != 401 {
		t.Errorf("wrong key: want 401, got %d", c)
	}
	if c := send(h, "GET", "/api/settings", DefaultAccessKey); c != 200 {
		t.Errorf("default key via header: want 200, got %d", c)
	}
	if c := send(h, "OPTIONS", "/api/settings", ""); c != 200 {
		t.Errorf("CORS preflight must pass, got %d", c)
	}
}

func TestQueryKeyOnlyForStreamAndWS(t *testing.T) {
	h, ak := newAuthTestServer(t)
	key := ak.Key()

	if c := send(h, "GET", "/api/files/stream?path=x&key="+key, ""); c != 200 {
		t.Errorf("stream with query key: want 200, got %d", c)
	}
	if c := send(h, "GET", "/ws?key="+key, ""); c != 200 {
		t.Errorf("ws with query key: want 200, got %d", c)
	}
	if c := send(h, "GET", "/api/settings?key="+key, ""); c != 401 {
		t.Errorf("query key on normal API must be refused, got %d", c)
	}
	if c := send(h, "POST", "/api/files/stream?key="+key, ""); c != 401 {
		t.Errorf("query key on POST must be refused, got %d", c)
	}
	if c := send(h, "POST", "/api/files/delete?key="+key, ""); c != 401 {
		t.Errorf("delete with query key must be refused, got %d", c)
	}
}

func TestSetKeyInvalidatesOldKey(t *testing.T) {
	h, ak := newAuthTestServer(t)
	if err := ak.SetKey("  maple-otter-cedar  "); err != nil {
		t.Fatal(err)
	}
	if ak.Key() != "maple-otter-cedar" || ak.IsDefault() {
		t.Fatalf("key not updated: %q", ak.Key())
	}
	if c := send(h, "GET", "/api/settings", DefaultAccessKey); c != 401 {
		t.Errorf("old default key after change: want 401, got %d", c)
	}
	if c := send(h, "GET", "/api/settings", "maple-otter-cedar"); c != 200 {
		t.Errorf("new key: want 200, got %d", c)
	}
}

func TestSetKeyValidation(t *testing.T) {
	_, ak := newAuthTestServer(t)
	for _, bad := range []string{"", "   ", "has space", "tab\there", strings.Repeat("x", maxAccessKeyLen+1)} {
		if err := ak.SetKey(bad); err == nil {
			t.Errorf("key %q should be rejected", bad)
		}
	}
	if ak.Key() != DefaultAccessKey {
		t.Errorf("rejected keys must not change the key, got %q", ak.Key())
	}
}

func TestKeyPersistsAcrossLoads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server_key")
	a, err := LoadAccessKeys(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SetKey("cedar-river-lamp"); err != nil {
		t.Fatal(err)
	}
	b, err := LoadAccessKeys(path)
	if err != nil {
		t.Fatal(err)
	}
	if b.Key() != "cedar-river-lamp" {
		t.Errorf("key not persisted: %q", b.Key())
	}
}

func TestOriginAllowed(t *testing.T) {
	r := httptest.NewRequest("GET", "http://nas.local:8080/api/settings", nil)
	r.Host = "nas.local:8080"
	cases := map[string]bool{
		"http://nas.local:8080":  true,
		"http://localhost:5173":  true,
		"http://127.0.0.1:8080":  true,
		"wails://wails":          true,
		"http://wails.localhost": true,
		"https://evil.example":   false,
		"http://nas.local:9999":  false,
		"null":                   false,
	}
	for origin, want := range cases {
		if got := originAllowed(r, origin); got != want {
			t.Errorf("originAllowed(%q) = %v, want %v", origin, got, want)
		}
	}
}

func TestRedactKey(t *testing.T) {
	got := redactKey("/api/files/stream?path=%2Fa.mp4&key=VDFusion&x=1")
	if strings.Contains(got, "VDFusion") || !strings.Contains(got, "key=REDACTED&x=1") {
		t.Errorf("key not redacted: %s", got)
	}
}

// A page that has not got its key yet fires a burst of requests (and a WebSocket that keeps
// reconnecting). Those are not guesses and must never lock the real user out.
func TestRequestsWithoutAKeyNeverTriggerTheLockout(t *testing.T) {
	h, ak := newAuthTestServer(t)
	for i := 0; i < maxAuthFailures*5; i++ {
		if c := send(h, "GET", "/api/settings", ""); c != 401 {
			t.Fatalf("request %d without a key: want 401, got %d", i, c)
		}
	}
	if c := send(h, "GET", "/api/settings", ak.Key()); c != 200 {
		t.Errorf("after a burst of key-less requests the real key must still work, got %d", c)
	}
}

// A stale key held by another tab or device (after the key was changed) is retried forever by
// its reconnect loop. Repeating the same wrong key is not a brute-force attempt.
func TestRepeatingTheSameWrongKeyDoesNotLockOut(t *testing.T) {
	h, ak := newAuthTestServer(t)
	for i := 0; i < maxAuthFailures*5; i++ {
		send(h, "GET", "/api/settings", "stale-old-key")
	}
	if c := send(h, "GET", "/api/settings", ak.Key()); c != 200 {
		t.Errorf("one stale key repeated must not block the right key, got %d", c)
	}
}

func TestManyDifferentWrongKeysLockOutEvenAKeylessRequestStillGets401(t *testing.T) {
	h, ak := newAuthTestServer(t)
	for i := 0; i < maxAuthFailures; i++ {
		send(h, "GET", "/api/settings", fmt.Sprintf("guess-%d", i))
	}
	if c := send(h, "GET", "/api/settings", ak.Key()); c != 429 {
		t.Errorf("after %d distinct wrong keys even the right key must wait, got %d", maxAuthFailures, c)
	}
	// The page must still be able to show its key prompt, which only appears on a 401.
	if c := send(h, "GET", "/api/settings", ""); c != 401 {
		t.Errorf("a key-less request while locked out must still get 401 so the prompt can appear, got %d", c)
	}
}
