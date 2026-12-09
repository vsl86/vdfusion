package version

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"
)

var (
	// Version is the current version of the application.
	// This is intended to be overridden at build time using ldflags:
	//   -ldflags "-X vdfusion/internal/version.Version=v1.0.0"
	Version = "v0.0.0-dev"

	// Commit is the git commit hash the application was built from.
	// This is intended to be overridden at build time using ldflags:
	//   -ldflags "-X vdfusion/internal/version.Commit=abcd123"
	Commit = "none"

	// BootID is a unique identifier generated once per backend process start.
	// Used by clients to persist activity/system logs across UI reloads while
	// clearing them automatically when the backend process/container restarts.
	BootID string
)

func init() {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err == nil {
		BootID = hex.EncodeToString(b)
	} else {
		BootID = fmt.Sprintf("%x", time.Now().UnixNano())
	}
}
