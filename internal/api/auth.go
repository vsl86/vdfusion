package api

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	accessKeyWords  = 3
	maxAuthFailures = 20
	authFailWindow  = 10 * time.Minute
	authBlockFor    = 10 * time.Minute
)

// AccessKeys guards the HTTP API with a short, memorable key (e.g. "amber-river-tiger").
// The key persists in a file so it stays stable across restarts until rotated.
type AccessKeys struct {
	mu       sync.Mutex
	path     string
	key      string
	failures map[string]*authFailure
}

type authFailure struct {
	count      int
	windowEnd  time.Time
	blockUntil time.Time
}

func LoadOrCreateAccessKeys(path string) (*AccessKeys, error) {
	ak := &AccessKeys{path: path, failures: map[string]*authFailure{}}
	data, err := os.ReadFile(path)
	if err == nil {
		if k := strings.TrimSpace(string(data)); k != "" {
			ak.key = k
			return ak, nil
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if _, err := ak.Rotate(); err != nil {
		return nil, err
	}
	return ak, nil
}

func (a *AccessKeys) Key() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.key
}

// Rotate replaces the key; the old one stops working immediately.
func (a *AccessKeys) Rotate() (string, error) {
	k, err := generateAccessKey()
	if err != nil {
		return "", err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(a.path), 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(a.path, []byte(k+"\n"), 0o600); err != nil {
		return "", err
	}
	a.key = k
	a.failures = map[string]*authFailure{}
	return k, nil
}

func generateAccessKey() (string, error) {
	words := make([]string, accessKeyWords)
	for i := range words {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(accessKeyWordList))))
		if err != nil {
			return "", err
		}
		words[i] = accessKeyWordList[n.Int64()]
	}
	return strings.Join(words, "-"), nil
}

func (a *AccessKeys) matches(candidate string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if candidate == "" || a.key == "" {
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

func (a *AccessKeys) recordFailure(ip string) {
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
	if now.After(f.windowEnd) {
		f.count = 0
		f.windowEnd = now.Add(authFailWindow)
	}
	f.count++
	if f.count >= maxAuthFailures {
		f.blockUntil = now.Add(authBlockFor)
		f.count = 0
	}
}

// presentedKey reads the key from "Authorization: Bearer <key>" or, for
// browser APIs that cannot set headers (WebSocket, <video src>), from ?key=.
func presentedKey(r *http.Request) string {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
	}
	return r.URL.Query().Get("key")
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

// accessKeyMiddleware enforces the key on /api and /ws when keys are configured.
// Static frontend assets stay public so the UI can load and ask for the key.
func (s *Server) accessKeyMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		keys := s.keys
		if keys == nil || r.Method == http.MethodOptions || !isProtectedPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		ip := clientIP(r)
		if keys.blocked(ip) {
			s.jsonError(w, "too many failed attempts, try again later", http.StatusTooManyRequests)
			return
		}
		if !keys.matches(presentedKey(r)) {
			keys.recordFailure(ip)
			s.jsonError(w, "access key required", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) SetAccessKeys(k *AccessKeys) {
	s.keys = k
}

func (s *Server) handleRotateAccessKey(w http.ResponseWriter, r *http.Request) {
	if s.keys == nil {
		s.jsonError(w, "access key is not enabled", http.StatusNotFound)
		return
	}
	k, err := s.keys.Rotate()
	if err != nil {
		s.jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"key": k})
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
	_ = json.NewEncoder(w).Encode(map[string]string{"key": s.keys.Key()})
}

var accessKeyWordList = []string{
	"able", "acid", "agent", "alarm", "album", "alpha", "amber", "angel", "apple", "arrow",
	"atlas", "autumn", "badge", "baker", "banjo", "basil", "beach", "berry", "bison", "blade",
	"bloom", "boat", "bonus", "brave", "bread", "brick", "bridge", "brook", "cabin", "cable",
	"camel", "candy", "canoe", "cargo", "cedar", "chair", "chalk", "charm", "chess", "chief",
	"cider", "cliff", "cloud", "clover", "coast", "cobra", "comet", "coral", "craft", "crane",
	"crown", "daisy", "dance", "delta", "denim", "diary", "disco", "dolphin", "dragon", "dream",
	"eagle", "earth", "ember", "engine", "fable", "falcon", "fancy", "farm", "feast", "fern",
	"field", "finch", "flame", "flint", "flute", "forest", "fossil", "frost", "galaxy", "garden",
	"gecko", "giant", "glade", "globe", "grape", "grove", "guitar", "harbor", "hazel", "heron",
	"honey", "horizon", "hotel", "humble", "icon", "igloo", "indigo", "island", "ivory", "jade",
	"jazz", "jelly", "jewel", "jolly", "jungle", "kayak", "kettle", "kiwi", "koala", "lake",
	"lantern", "lemon", "lilac", "lizard", "lotus", "lucky", "lunar", "magnet", "mango", "maple",
	"marble", "meadow", "melon", "mirror", "mocha", "moon", "mosaic", "motor", "nectar", "nest",
	"noble", "north", "novel", "oasis", "ocean", "olive", "onyx", "opal", "orbit", "orchid",
	"otter", "oyster", "paddle", "panda", "paper", "peach", "pearl", "pepper", "piano", "pilot",
	"pine", "pixel", "planet", "plum", "polar", "pond", "poppy", "prism", "pumpkin", "puzzle",
	"quartz", "quest", "quiet", "quilt", "rabbit", "radio", "rain", "raven", "reef", "river",
	"robin", "rocket", "rose", "ruby", "saddle", "sage", "salmon", "sand", "satin", "scout",
	"shadow", "shell", "silver", "sketch", "slate", "smile", "snow", "solar", "spark", "spice",
	"spruce", "star", "stone", "storm", "sugar", "summer", "sunset", "swan", "table", "tango",
	"teapot", "thunder", "tiger", "timber", "topaz", "torch", "tower", "trail", "tulip", "tundra",
	"turtle", "umber", "unity", "valley", "velvet", "violet", "voyage", "walnut", "water", "wheat",
	"willow", "window", "winter", "wolf", "yacht", "yellow", "zebra", "zephyr", "zinc", "zonal",
}
