package engine

import (
	"testing"

	"vdfusion/internal/config"
	"vdfusion/internal/db"
)

func TestValidEmbeddings(t *testing.T) {
	vec := func(n int) []float32 { return make([]float32, n) }
	for _, tc := range []struct {
		name string
		embs [][]float32
		dim  int
		want bool
	}{
		{"correct size", [][]float32{vec(384), vec(384)}, 384, true},
		{"another model's size", [][]float32{vec(512), vec(512)}, 384, false},
		{"one odd frame", [][]float32{vec(384), vec(512)}, 384, false},
		{"empty", nil, 384, false},
		{"model unknown (dim 0) accepts any size", [][]float32{vec(512)}, 0, true},
	} {
		if got := validEmbeddings(tc.embs, tc.dim); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A pair whose vectors differ in size cannot be scored neurally; that must show up in the stats
// instead of silently becoming a pHash-only decision.
func TestDimensionMismatchIsCounted(t *testing.T) {
	e := NewComparisonEngine()
	a := db.FileRecord{NeuralEmbeddings: embeddingsFromTimeline([][]float32{makeUnitVecDim(384, 1), makeUnitVecDim(384, 1)}), PHashV2s: []uint64{1}}
	b := db.FileRecord{NeuralEmbeddings: embeddingsFromTimeline([][]float32{makeUnitVecDim(512, 1), makeUnitVecDim(512, 1)}), PHashV2s: []uint64{1}}

	local := &counters{}
	e.isDuplicateWithStats(&a, &b, config.Settings{Percent: 90}, local)
	if local.dimMismatch != 1 {
		t.Errorf("dimMismatch = %d, want 1", local.dimMismatch)
	}
	same := &counters{}
	e.isDuplicateWithStats(&a, &a, config.Settings{Percent: 90}, same)
	if same.dimMismatch != 0 {
		t.Errorf("same-size pair must not count, got %d", same.dimMismatch)
	}
}
