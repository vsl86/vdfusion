package engine

import (
	"testing"

	"vdfusion/internal/config"
	"vdfusion/internal/db"
	"vdfusion/internal/neural"
)

func TestCrossQualitySlackIsPerModel(t *testing.T) {
	e := NewComparisonEngine()
	for _, tc := range []struct {
		model string
		want  float64
	}{
		{neural.ModelDINOv2Small, 0}, // off: its frame scores spread too widely for a fixed slack
		{"", 0},                      // no model recorded: the default model, DINOv2
		{neural.LegacyModelID, defaultCrossQualitySlack}, // retired model: no longer special
		{"some-unknown-model", defaultCrossQualitySlack},
	} {
		if got := e.resolveSlack(config.Settings{NeuralModel: tc.model}); got != tc.want {
			t.Errorf("resolveSlack(%q) = %v, want %v", tc.model, got, tc.want)
		}
	}
}

// With the slack off, a pair below the threshold is never accepted, however sharp some frames are.
func TestNoSlackRejectsBelowThresholdPairs(t *testing.T) {
	const dim = 384
	base := makeUnitVecDim(dim, 1.0)
	blur := makeUnitVecDim(dim, 0.74)
	sharp := makeUnitVecDim(dim, 0.85)
	ta := make([][]float32, 16)
	tb := make([][]float32, 16)
	for i := range ta {
		ta[i] = base
		tb[i] = blur
		if i%4 == 0 {
			tb[i] = sharp
		}
	}
	a := db.FileRecord{NeuralEmbeddings: embeddingsFromTimeline(ta)}
	b := db.FileRecord{NeuralEmbeddings: embeddingsFromTimeline(tb)}
	cfg := config.Settings{Percent: 90}

	e := NewComparisonEngine()
	if isDup, _ := e.isDuplicate(&a, &b, cfg); !isDup {
		t.Fatal("with the default slack this cross-quality pair should be accepted")
	}
	e.slackValue = 0
	if isDup, score := e.isDuplicate(&a, &b, cfg); isDup {
		t.Fatalf("with slack 0 a pair below the threshold must be rejected, score %v", score)
	}
}
