package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	// DefaultAccessKey applies until the owner sets their own. Anyone who can
	// reach the server can read this, so the UI nags until it is changed.
	DefaultAccessKey = "VDFusion"
	maxAccessKeyLen  = 64
	maxAuthFailures  = 20
	authFailWindow   = 10 * time.Minute
	authBlockFor     = 10 * time.Minute
)

// AccessKeys guards the HTTP API with one shared key. The key is stored in a
// file next to the database; until it is set, DefaultAccessKey applies.
type AccessKeys struct {
	mu       sync.Mutex
	path     string
	key      string
	failures map[string]*authFailure
}

// authFailure tracks the wrong keys one client has presented. Brute force means many different
// guesses, so only distinct wrong keys count: a stale tab retrying the same old key forever, or a
// page that has not got its key yet, must never lock the real user out.
type authFailure struct {
	keys       map[[32]byte]struct{}
	windowEnd  time.Time
	blockUntil time.Time
}

func LoadAccessKeys(path string) (*AccessKeys, error) {
	ak := &AccessKeys{path: path, key: DefaultAccessKey, failures: map[string]*authFailure{}}
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		if k := strings.TrimSpace(string(data)); k != "" {
			ak.key = k
		}
	case !os.IsNotExist(err):
		return nil, err
	}
	return ak, nil
}

func (a *AccessKeys) Key() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.key
}

func (a *AccessKeys) IsDefault() bool {
	return a.Key() == DefaultAccessKey
}

var errInvalidAccessKey = errors.New("key must be 1-64 characters with no spaces")

func validateAccessKey(k string) error {
	if k == "" || len(k) > maxAccessKeyLen {
		return errInvalidAccessKey
	}
	for _, r := range k {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return errInvalidAccessKey
		}
	}
	return nil
}

// SetKey replaces the key; the previous one stops working immediately.
func (a *AccessKeys) SetKey(k string) error {
	k = strings.TrimSpace(k)
	if err := validateAccessKey(k); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(a.path), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(a.path, []byte(k+"\n"), 0o600); err != nil {
		return err
	}
	a.key = k
	a.failures = map[string]*authFailure{}
	return nil
}

func (a *AccessKeys) matches(candidate string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if candidate == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(candidate), []byte(a.key)) == 1
}

func (a *AccessKeys) blocked(ip string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	f := a.failures[ip]
	return f != nil && time.Now().Before(f.blockUntil)
}

func (a *AccessKeys) recordFailure(ip, presented string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	for k, f := range a.failures {
		if now.After(f.windowEnd) && now.After(f.blockUntil) {
			delete(a.failures, k)
		}
	}
	f := a.failures[ip]
	if f == nil {
		f = &authFailure{}
		a.failures[ip] = f
	}
	if now.After(f.windowEnd) || f.keys == nil {
		f.keys = map[[32]byte]struct{}{}
		f.windowEnd = now.Add(authFailWindow)
	}
	f.keys[sha256.Sum256([]byte(presented))] = struct{}{}
	if len(f.keys) >= maxAuthFailures {
		f.blockUntil = now.Add(authBlockFor)
		f.keys = map[[32]byte]struct{}{}
	}
}

// queryKeyAllowed limits ?key= to the two GETs a browser cannot send headers
// for (WebSocket handshake and <video src>). Every other request must use the
// Authorization header, which a cross-site page cannot attach without a CORS
// preflight that the origin check refuses.
func queryKeyAllowed(r *http.Request) bool {
	return r.Method == http.MethodGet && (r.URL.Path == "/ws" || r.URL.Path == "/api/files/stream")
}

func presentedKey(r *http.Request) string {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
	}
	if queryKeyAllowed(r) {
		return r.URL.Query().Get("key")
	}
	return ""
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

var keyQueryRe = regexp.MustCompile(`([?&]key=)[^&]*`)

// redactKey keeps the access key out of request logs (which are broadcast to the UI).
func redactKey(uri string) string {
	return keyQueryRe.ReplaceAllString(uri, "${1}REDACTED")
}

func isProtectedPath(p string) bool {
	return p == "/ws" || p == "/api" || strings.HasPrefix(p, "/api/")
}

// originAllowed lets browser pages call the API only from the server's own
// host, loopback (dev server), or the desktop app's webview. Any other website
// is refused, which matters because the default key is public.
func originAllowed(r *http.Request, origin string) bool {
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if u.Scheme == "wails" || u.Hostname() == "wails" || u.Hostname() == "wails.localhost" {
		return true
	}
	switch u.Hostname() {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return strings.EqualFold(u.Host, r.Host)
}

// accessKeyMiddleware enforces the key on /api and /ws when keys are configured.
// Static frontend assets stay public so the UI can load and ask for the key.
func (s *Server) accessKeyMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		keys := s.keys
		if keys == nil || r.Method == http.MethodOptions || !isProtectedPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		presented := presentedKey(r)
		if presented == "" {
			// No key is not a guess: never counted, and never answered with 429, so the page can
			// always get the 401 that makes it show the key prompt.
			s.jsonError(w, "access key required", http.StatusUnauthorized)
			return
		}
		ip := clientIP(r)
		if keys.blocked(ip) {
			s.jsonError(w, "too many failed attempts, try again later", http.StatusTooManyRequests)
			return
		}
		if !keys.matches(presented) {
			keys.recordFailure(ip, presented)
			s.jsonError(w, "access key required", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) SetAccessKeys(k *AccessKeys) {
	s.keys = k
}

// handleVerifyAccessKey lets the UI check a key; the middleware has already
// rejected bad keys, so reaching here means the key is valid.
func (s *Server) handleVerifyAccessKey(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}

func (s *Server) handleGetAccessKey(w http.ResponseWriter, r *http.Request) {
	if s.keys == nil {
		s.jsonError(w, "access key is not enabled", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"key": s.keys.Key(), "is_default": s.keys.IsDefault()})
}

func (s *Server) handleSetAccessKey(w http.ResponseWriter, r *http.Request) {
	if s.keys == nil {
		s.jsonError(w, "access key is not enabled", http.StatusNotFound)
		return
	}
	var body struct {
		Key string `json:"key"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil {
		s.jsonError(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if err := s.keys.SetKey(body.Key); err != nil {
		code := http.StatusInternalServerError
		if errors.Is(err, errInvalidAccessKey) {
			code = http.StatusBadRequest
		}
		s.jsonError(w, err.Error(), code)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"key": s.keys.Key(), "is_default": s.keys.IsDefault()})
}
