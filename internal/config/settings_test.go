package config

import (
	"os"
	"path/filepath"
	"testing"

	"vdfusion/internal/neural"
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

func TestRetiredOrUnknownModelFallsBackToTheDefault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"neural_model":"clip-vit-b32","percent":90}`), 0o600); err != nil {
		t.Fatal(err)
	}
	sm := NewSettingsManager(path)
	if got := sm.Get().NeuralModel; got != neural.DefaultModelID {
		t.Errorf("old settings file selecting CLIP: got %q, want the default %q", got, neural.DefaultModelID)
	}
	if sm.Get().Percent != 90 {
		t.Error("other settings must survive normalization")
	}

	for _, bad := range []string{"clip-vit-b32", "no-such-model", ""} {
		s := sm.Get()
		s.NeuralModel = bad
		if err := sm.Update(s); err != nil {
			t.Fatal(err)
		}
		if got := sm.Get().NeuralModel; got != neural.DefaultModelID {
			t.Errorf("Update with model %q stored %q, want %q", bad, got, neural.DefaultModelID)
		}
	}

	s := sm.Get()
	s.NeuralModel = neural.ModelDINOv2Small
	if err := sm.Update(s); err != nil || sm.Get().NeuralModel != neural.ModelDINOv2Small {
		t.Errorf("a supported model must be kept: %v %q", err, sm.Get().NeuralModel)
	}
}
