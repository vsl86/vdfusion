package config

import (
	"path/filepath"
	"testing"
)

func TestResetMatchesFirstRunDefaults(t *testing.T) {
	sm := NewSettingsManager(filepath.Join(t.TempDir(), "settings.json"))
	first := sm.Get()

	changed := first
	changed.Thumbnails = 99
	changed.Percent = 50
	if err := sm.Update(changed); err != nil {
		t.Fatal(err)
	}
	if err := sm.Reset(); err != nil {
		t.Fatal(err)
	}
	after := sm.Get()
	if after.Thumbnails != first.Thumbnails || after.Percent != first.Percent {
		t.Errorf("Reset() diverged from first-run defaults: first=%+v after=%+v", first, after)
	}
}
