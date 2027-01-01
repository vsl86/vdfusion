package engine

import (
	"context"
	"math"
	"testing"

	"vdfusion/internal/config"
	"vdfusion/internal/db"
)

func TestComparisonEngine(t *testing.T) {
	// Create test neural embeddings
	testVec1 := [][]float32{{1, 0, 0, 0}}
	testVec2 := [][]float32{{1, 0, 0, 0}}
	testVec3 := [][]float32{{0, 1, 0, 0}}

	tests := []struct {
		name        string
		records     []db.FileRecord
		ignored     []db.IgnoredGroup
		settings    config.Settings
		wantGroups  int
		wantEachLen []int
	}{
		{
			name: "Two identical files",
			records: []db.FileRecord{
				{Path: "/file1.mp4", Size: 100, Duration: 10, Width: 1920, Height: 1080, PHashV2s: []uint64{0xDEADBEEF}},
				{Path: "/file2.mp4", Size: 100, Duration: 10, Width: 1920, Height: 1080, PHashV2s: []uint64{0xDEADBEEF}},
			},
			ignored:     nil,
			settings:    config.Settings{Percent: 90, PercentDurationDifference: 20, Thumbnails: 4, Concurrency: 2},
			wantGroups:  1,
			wantEachLen: []int{2},
		},
		{
			name: "Three identical files",
			records: []db.FileRecord{
				{Path: "/file1.mp4", Size: 100, Duration: 10, Width: 1920, Height: 1080, PHashV2s: []uint64{0xDEADBEEF}},
				{Path: "/file2.mp4", Size: 100, Duration: 10, Width: 1920, Height: 1080, PHashV2s: []uint64{0xDEADBEEF}},
				{Path: "/file3.mp4", Size: 100, Duration: 10, Width: 1920, Height: 1080, PHashV2s: []uint64{0xDEADBEEF}},
			},
			ignored:     nil,
			settings:    config.Settings{Percent: 90, PercentDurationDifference: 20, Thumbnails: 4, Concurrency: 2},
			wantGroups:  1,
			wantEachLen: []int{3},
		},
		{
			name: "Two different files",
			records: []db.FileRecord{
				{Path: "/file1.mp4", Size: 100, Duration: 10, Width: 1920, Height: 1080, PHashV2s: []uint64{0xDEADBEEF}},
				{Path: "/file2.mp4", Size: 200, Duration: 20, Width: 3840, Height: 2160, PHashV2s: []uint64{0xBADC0FFE}},
			},
			ignored:    nil,
			settings:   config.Settings{Percent: 90, PercentDurationDifference: 20, Thumbnails: 4, Concurrency: 2},
			wantGroups: 0,
		},
		{
			name: "Ignored group should not appear",
			records: []db.FileRecord{
				{Path: "/file1.mp4", Size: 100, Duration: 10, Width: 1920, Height: 1080, PHashV2s: []uint64{0xDEADBEEF}},
				{Path: "/file2.mp4", Size: 100, Duration: 10, Width: 1920, Height: 1080, PHashV2s: []uint64{0xDEADBEEF}},
			},
			ignored: []db.IgnoredGroup{
				{IdentifierHashes: []string{
					(&db.FileRecord{Path: "/file1.mp4", Size: 100, Duration: 10}).GetIdentifierHash(),
					(&db.FileRecord{Path: "/file2.mp4", Size: 100, Duration: 10}).GetIdentifierHash(),
				}},
			},
			settings:   config.Settings{Percent: 90, PercentDurationDifference: 20, Thumbnails: 4, Concurrency: 2},
			wantGroups: 0,
		},
		{
			name: "Two files with identical neural embeddings",
			records: []db.FileRecord{
				{Path: "/file1.mp4", Size: 100, Duration: 10, Width: 1920, Height: 1080, NeuralEmbeddings: testVec1},
				{Path: "/file2.mp4", Size: 100, Duration: 10, Width: 1920, Height: 1080, NeuralEmbeddings: testVec2},
			},
			ignored:     nil,
			settings:    config.Settings{Percent: 90, PercentDurationDifference: 20, Thumbnails: 4, Concurrency: 2},
			wantGroups:  1,
			wantEachLen: []int{2},
		},
		{
			name: "Two files with different neural embeddings",
			records: []db.FileRecord{
				{Path: "/file1.mp4", Size: 100, Duration: 10, Width: 1920, Height: 1080, NeuralEmbeddings: testVec1},
				{Path: "/file2.mp4", Size: 100, Duration: 10, Width: 1920, Height: 1080, NeuralEmbeddings: testVec3},
			},
			ignored:    nil,
			settings:   config.Settings{Percent: 90, PercentDurationDifference: 20, Thumbnails: 4, Concurrency: 2},
			wantGroups: 0,
		},
		{
			// Transitive chain: 1-2 match (dist 4 = 93.75% >= 90%), 2-3 match (dist 4 = 93.75% >= 90%).
			// But 1-3 is dist 8 (87.5% < 90%).
			// Both accepted pairs must stay visible: file 2 matches both, so it anchors one group
			// holding all three. Dropping file 3 would hide the 2-3 match.
			name: "Transitive chain keeps every matched pair visible",
			records: []db.FileRecord{
				{Path: "/f1.mp4", Size: 200, Duration: 10, Width: 1920, Height: 1080, PHashV2s: []uint64{0x0000000000000000}},
				{Path: "/f2.mp4", Size: 190, Duration: 10, Width: 1920, Height: 1080, PHashV2s: []uint64{0x000000000000000F}},
				{Path: "/f3.mp4", Size: 180, Duration: 10, Width: 1920, Height: 1080, PHashV2s: []uint64{0x00000000000000FF}},
			},
			ignored:     nil,
			settings:    config.Settings{Percent: 90, PercentDurationDifference: 20, Thumbnails: 4, Concurrency: 2},
			wantGroups:  1,
			wantEachLen: []int{3},
		},
	}

	e := NewComparisonEngine()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			groups := e.Compare(ctx, tt.records, tt.ignored, tt.settings, nil)
			if len(groups) != tt.wantGroups {
				t.Fatalf("Compare() got %d groups, want %d", len(groups), tt.wantGroups)
			}
			if tt.wantEachLen != nil {
				for i, g := range groups {
					if len(g.Files) != tt.wantEachLen[i] {
						t.Errorf("Group %d has %d files, want %d", i, len(g.Files), tt.wantEachLen[i])
					}
				}
			}
		})
	}
}

func TestIsDuplicate(t *testing.T) {
	testVec1 := [][]float32{{1, 0, 0, 0}}
	testVec2 := [][]float32{{1, 0, 0, 0}}
	testVec3 := [][]float32{{0, 1, 0, 0}}

	tests := []struct {
		name      string
		a         db.FileRecord
		b         db.FileRecord
		settings  config.Settings
		wantIs    bool
		wantScore float64
	}{
		{
			name:      "Identical phashes",
			a:         db.FileRecord{PHashV2s: []uint64{0xDEADBEEF}},
			b:         db.FileRecord{PHashV2s: []uint64{0xDEADBEEF}},
			settings:  config.Settings{Percent: 90},
			wantIs:    true,
			wantScore: 1.0,
		},
		{
			name:     "Different phashes",
			a:        db.FileRecord{PHashV2s: []uint64{0xDEADBEEF}},
			b:        db.FileRecord{PHashV2s: []uint64{0xBADC0FFE}},
			settings: config.Settings{Percent: 90},
			wantIs:   false,
		},
		{
			name:      "Identical neural embeddings",
			a:         db.FileRecord{NeuralEmbeddings: testVec1},
			b:         db.FileRecord{NeuralEmbeddings: testVec2},
			settings:  config.Settings{Percent: 90},
			wantIs:    true,
			wantScore: 1.0,
		},
		{
			name:     "Different neural embeddings",
			a:        db.FileRecord{NeuralEmbeddings: testVec1},
			b:        db.FileRecord{NeuralEmbeddings: testVec3},
			settings: config.Settings{Percent: 90},
			wantIs:   false,
		},
		{
			name: "Neural match blocked by low pHash gate",
			a: db.FileRecord{
				PHashV2s:         []uint64{0},
				NeuralEmbeddings: testVec1,
			},
			b: db.FileRecord{
				PHashV2s:         []uint64{(1 << 39) - 1},
				NeuralEmbeddings: testVec2,
			},
			settings: config.Settings{Percent: 90, NeuralPhashGate: 60},
			wantIs:   false,
		},
	}

	e := NewComparisonEngine()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isDup, score := e.isDuplicate(&tt.a, &tt.b, tt.settings)
			if isDup != tt.wantIs {
				t.Errorf("isDuplicate() isDup = %v, want %v", isDup, tt.wantIs)
			}
			if tt.wantScore != 0.0 && score != tt.wantScore {
				t.Errorf("isDuplicate() score = %v, want %v", score, tt.wantScore)
			}
		})
	}
}

func TestTrimTolerantAlignment(t *testing.T) {
	e := NewComparisonEngine()

	t.Run("phash shifted by trimmed intro", func(t *testing.T) {
		a := db.FileRecord{PHashV2s: phashesFromTimeline([]uint64{1, 2, 3, 4})}
		b := db.FileRecord{PHashV2s: phashesFromTimeline([]uint64{99, 1, 2, 3, 4})}
		if got := e.phashSimilarity(&a, &b); got != 1.0 {
			t.Fatalf("phashSimilarity() = %v, want 1", got)
		}
	})

	t.Run("neural shifted by trimmed intro", func(t *testing.T) {
		e1 := []float32{1, 0, 0, 0}
		e2 := []float32{0, 1, 0, 0}
		e3 := []float32{0, 0, 1, 0}
		other := []float32{0, 0, 0, 1}
		a := db.FileRecord{NeuralEmbeddings: embeddingsFromTimeline([][]float32{e1, e2, e3})}
		b := db.FileRecord{NeuralEmbeddings: embeddingsFromTimeline([][]float32{other, e1, e2, e3})}

		isDup, score := e.isDuplicate(&a, &b, config.Settings{Percent: 95})
		if !isDup {
			t.Fatalf("isDuplicate() = false, want true; score=%v", score)
		}
		if score != 1.0 {
			t.Fatalf("isDuplicate() score = %v, want 1", score)
		}
	})

	t.Run("Configurable NeuralPhashGate threshold", func(t *testing.T) {
		e := NewComparisonEngine()
		e1 := []float32{1, 0, 0, 0}
		// Identical embeddings (score = 1.0)
		a := db.FileRecord{
			// Low pHash similarity (~50%)
			PHashV2s:         []uint64{0x0000000000000000},
			NeuralEmbeddings: [][]float32{e1},
		}
		b := db.FileRecord{
			// 32 bits different out of 64 -> dist 32 -> score = 1 - 32/64 = 0.50
			PHashV2s:         []uint64{0x00000000FFFFFFFF},
			NeuralEmbeddings: [][]float32{e1},
		}

		// Case 1: Default gate at 60% -> 0.50 < 0.60 -> skipped by gate
		local := &counters{}
		isDup, _ := e.isDuplicateWithStats(&a, &b, config.Settings{Percent: 90, NeuralPhashGate: 60}, local)
		if isDup {
			t.Fatalf("expected isDup=false when phash < gate")
		}
		if local.neuralGateSkip != 1 {
			t.Fatalf("expected neuralGateSkip=1, got %d", local.neuralGateSkip)
		}

		// Case 2: Lowered gate at 40% -> 0.50 >= 0.40 -> passes gate and matches via neural
		local2 := &counters{}
		isDup2, score2 := e.isDuplicateWithStats(&a, &b, config.Settings{Percent: 90, NeuralPhashGate: 40}, local2)
		if !isDup2 {
			t.Fatalf("expected isDup=true when phash >= gate, got false with score=%v", score2)
		}
		if local2.neuralGateSkip != 0 {
			t.Fatalf("expected neuralGateSkip=0, got %d", local2.neuralGateSkip)
		}
		if local2.neuralComp != 1 {
			t.Fatalf("expected neuralComp=1, got %d", local2.neuralComp)
		}

		// Case 3: Gate disabled at 0% -> passes gate and matches via neural
		local3 := &counters{}
		isDup3, score3 := e.isDuplicateWithStats(&a, &b, config.Settings{Percent: 90, NeuralPhashGate: 0}, local3)
		if !isDup3 {
			t.Fatalf("expected isDup=true when gate is 0, got false with score=%v", score3)
		}
		if local3.neuralGateSkip != 0 {
			t.Fatalf("expected neuralGateSkip=0, got %d", local3.neuralGateSkip)
		}
	})
}

func makeUnitVec(c float32) []float32 {
	v := make([]float32, 512)
	v[0] = c
	v[1] = float32(math.Sqrt(float64(1.0 - c*c)))
	return v
}

func TestPeakFrameVerification(t *testing.T) {
	e := NewComparisonEngine()
	baseVec := makeUnitVec(1.0)

	t.Run("Flat genre noise at 95.0% similarity is rejected at Percent=95", func(t *testing.T) {
		// 16 frames where every frame has cosine similarity ~0.900 (normScore ~0.950).
		// Zero frames reach the peak threshold (>= 0.930 / norm >= 0.965).
		// This simulates unrelated videos in the same genre with similar color palette.
		noiseVec := makeUnitVec(0.900)
		timelineA := make([][]float32, 16)
		timelineB := make([][]float32, 16)
		for i := 0; i < 16; i++ {
			timelineA[i] = baseVec
			timelineB[i] = noiseVec
		}
		a := db.FileRecord{NeuralEmbeddings: embeddingsFromTimeline(timelineA)}
		b := db.FileRecord{NeuralEmbeddings: embeddingsFromTimeline(timelineB)}

		isDup, score := e.isDuplicate(&a, &b, config.Settings{Percent: 95})
		if isDup {
			t.Fatalf("expected isDup=false for flat genre noise without peak frames, got true with score=%v", score)
		}
		if score < 0.949 || score > 0.951 {
			t.Fatalf("expected honest score ~0.950, got %v", score)
		}
	})

	t.Run("Cross-quality duplicate (1440p vs 480p DivX) is accepted at Percent=96", func(t *testing.T) {
		// 16 frames:
		// 12 motion frames degraded by compression blur to cosine 0.86 (norm 0.930)
		// 4 dialogue frames sharp at cosine 0.95 (norm 0.975)
		// Overall average cosine = (12*0.86 + 4*0.95)/16 = 0.8825 -> normScore = 0.94125 (94.1%)
		// User threshold = 96.0%. Under pure average, 94.1% < 96% would be missed.
		// With 4 peak frames (>= 0.930) and normScore >= 0.940, it is accepted!
		blurVec := makeUnitVec(0.860)
		sharpVec := makeUnitVec(0.950)

		timelineA := make([][]float32, 16)
		timelineB := make([][]float32, 16)
		for i := 0; i < 16; i++ {
			timelineA[i] = baseVec
			if i%4 == 0 { // 4 sharp frames (i = 0, 4, 8, 12)
				timelineB[i] = sharpVec
			} else { // 12 blurry frames
				timelineB[i] = blurVec
			}
		}
		a := db.FileRecord{NeuralEmbeddings: embeddingsFromTimeline(timelineA)}
		b := db.FileRecord{NeuralEmbeddings: embeddingsFromTimeline(timelineB)}

		isDup, score := e.isDuplicate(&a, &b, config.Settings{Percent: 96})
		if !isDup {
			t.Fatalf("expected isDup=true for cross-quality duplicate with 4 peak frames, got false with score=%v", score)
		}
		if score < 0.940 || score > 0.955 {
			t.Fatalf("expected honest score between 0.940 and 0.955, got %v", score)
		}
	})

	t.Run("Cross-quality duplicate with trimmed intro is accepted", func(t *testing.T) {
		// Video A: 16 frames (4 intro frames + 12 content frames)
		// Video B: 12 frames (only the 12 content frames, intro trimmed)
		// In the 12 content frames: 4 sharp frames (cosine 0.95), 8 blurry frames (cosine 0.86)
		// Average in aligned window = (8*0.86 + 4*0.95)/12 = 0.890 -> normScore = 0.945 (94.5%)
		// User threshold = 96.0%.
		introVec := makeUnitVec(0.200) // Unrelated intro
		blurVec := makeUnitVec(0.860)
		sharpVec := makeUnitVec(0.950)

		timelineA := make([][]float32, 16)
		timelineB := make([][]float32, 12)

		// A: 4 intro frames
		for i := 0; i < 4; i++ {
			timelineA[i] = introVec
		}
		// A: 12 content frames
		for i := 0; i < 12; i++ {
			timelineA[4+i] = baseVec
		}
		// B: 12 content frames
		for i := 0; i < 12; i++ {
			if i%3 == 0 { // 4 sharp frames (i = 0, 3, 6, 9)
				timelineB[i] = sharpVec
			} else {
				timelineB[i] = blurVec
			}
		}

		a := db.FileRecord{NeuralEmbeddings: embeddingsFromTimeline(timelineA)}
		b := db.FileRecord{NeuralEmbeddings: embeddingsFromTimeline(timelineB)}

		isDup, score := e.isDuplicate(&a, &b, config.Settings{Percent: 96})
		if !isDup {
			t.Fatalf("expected isDup=true for cut duplicate with peak frames, got false with score=%v", score)
		}
		if score < 0.940 || score > 0.955 {
			t.Fatalf("expected honest score between 0.940 and 0.955, got %v", score)
		}
	})

	t.Run("Noise below 94.0% floor is rejected even with peaks", func(t *testing.T) {
		// 16 frames: 14 low frames at cosine 0.70 (norm 0.850), 2 peak frames at 0.95
		// Average cosine = (14*0.70 + 2*0.95)/16 = 0.73125 -> normScore = 0.8656
		// User threshold = 90%. Even though 2 frames spike, average is well below 94.0% floor.
		lowVec := makeUnitVec(0.700)
		sharpVec := makeUnitVec(0.950)

		timelineA := make([][]float32, 16)
		timelineB := make([][]float32, 16)
		for i := 0; i < 16; i++ {
			timelineA[i] = baseVec
			if i < 2 {
				timelineB[i] = sharpVec
			} else {
				timelineB[i] = lowVec
			}
		}
		a := db.FileRecord{NeuralEmbeddings: embeddingsFromTimeline(timelineA)}
		b := db.FileRecord{NeuralEmbeddings: embeddingsFromTimeline(timelineB)}

		isDup, _ := e.isDuplicate(&a, &b, config.Settings{Percent: 90})
		if isDup {
			t.Fatalf("expected isDup=false for noise below 94.0%% floor, got true")
		}
	})
}

func phashesFromTimeline(timeline []uint64) []uint64 {
	out := make([]uint64, len(timeline))
	for chronologicalPos, sampleIndex := range temporalSampleOrder(len(timeline)) {
		out[sampleIndex] = timeline[chronologicalPos]
	}
	return out
}

func embeddingsFromTimeline(timeline [][]float32) [][]float32 {
	out := make([][]float32, len(timeline))
	for chronologicalPos, sampleIndex := range temporalSampleOrder(len(timeline)) {
		out[sampleIndex] = timeline[chronologicalPos]
	}
	return out
}

func TestPHashHamming(t *testing.T) {
	tests := []struct {
		name string
		a    uint64
		b    uint64
		want int
	}{
		{"same", 0xDEADBEEF, 0xDEADBEEF, 0},
		{"different", 0xDEADBEEF, 0xBADC0FFE, 13},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := phashHamming(tt.a, tt.b)
			if got != tt.want {
				t.Errorf("phashHamming(%x, %x) = %d, want %d", tt.a, tt.b, got, tt.want)
			}
		})
	}
}

func BenchmarkNeuralSimilarity(b *testing.B) {
	e := NewComparisonEngine()
	vecA := make([][]float32, 4)
	vecB := make([][]float32, 4)
	for i := range 4 {
		vecA[i] = make([]float32, 512)
		vecB[i] = make([]float32, 512)
		vecA[i][0] = 1.0
		vecB[i][0] = 0.9
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		e.neuralSimilarity(vecA, vecB, peakCosine(0.96))
	}
}

func BenchmarkPHashSimilarity(b *testing.B) {
	e := NewComparisonEngine()
	recA := db.FileRecord{PHashV2s: make([]uint64, 16)}
	recB := db.FileRecord{PHashV2s: make([]uint64, 16)}
	for i := range 16 {
		recA.PHashV2s[i] = uint64(i * 0x123456789abcdef0)
		recB.PHashV2s[i] = uint64(i * 0x0fedcba987654321)
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		e.phashSimilarity(&recA, &recB)
	}
}

func BenchmarkNeuralSimilarity23(b *testing.B) {
	e := NewComparisonEngine()
	vecA := make([][]float32, 23)
	vecB := make([][]float32, 23)
	for i := range 23 {
		vecA[i] = make([]float32, 384)
		vecB[i] = make([]float32, 384)
		vecA[i][0] = 1.0
		vecB[i][0] = 0.9
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		e.neuralSimilarity(vecA, vecB, peakCosine(0.96))
	}
}

func BenchmarkPHashSimilarity23(b *testing.B) {
	e := NewComparisonEngine()
	recA := db.FileRecord{PHashV2s: make([]uint64, 23)}
	recB := db.FileRecord{PHashV2s: make([]uint64, 23)}
	for i := range 23 {
		recA.PHashV2s[i] = uint64(i * 0x123456789abcdef0)
		recB.PHashV2s[i] = uint64(i * 0x0fedcba987654321)
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		e.phashSimilarity(&recA, &recB)
	}
}

func TestNeuralDimensionMismatch(t *testing.T) {
	e := NewComparisonEngine()
	vec512 := make([]float32, 512)
	vec384 := make([]float32, 384)
	vec512[0] = 1.0
	vec384[0] = 1.0

	if score, ok := e.neuralSimilarity([][]float32{vec512}, [][]float32{vec384}, peakCosine(0.96)); ok || score.avg != 0 {
		t.Fatalf("expected (0, false) for 512-d vs 384-d mismatch, got (%v, %v)", score, ok)
	}

	// Same 384-d vectors (DINOv2-Small) should match cleanly
	if score, ok := e.neuralSimilarity([][]float32{vec384}, [][]float32{vec384}, peakCosine(0.96)); !ok || score.avg != 1.0 {
		t.Fatalf("expected (1.0, true) for matching 384-d vectors, got (%v, %v)", score, ok)
	}
}

func makeUnitVecDim(dim int, c float32) []float32 {
	v := make([]float32, dim)
	v[0] = c
	v[1] = float32(math.Sqrt(float64(1.0 - c*c)))
	return v
}

func TestPeakCosineIsRelativeToThreshold(t *testing.T) {
	for _, tc := range []struct{ required, want float64 }{
		{0.96, 0.930}, // the CLIP-calibrated value
		{0.90, 0.810},
		{0.999, 1.0}, // clamped
	} {
		if got := peakCosine(tc.required); math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("peakCosine(%v) = %v, want %v", tc.required, got, tc.want)
		}
	}
}

// The peak-frame rules must behave the same at a lower threshold on a different
// embedding size (DINOv2-style: 384-d, user threshold tuned to 90%).
func TestPeakFrameRulesScaleToLowerThresholds(t *testing.T) {
	const dim = 384
	e := NewComparisonEngine()
	base := makeUnitVecDim(dim, 1.0)
	cfg := config.Settings{Percent: 90}

	timelines := func(b func(i int) []float32) (db.FileRecord, db.FileRecord) {
		ta := make([][]float32, 16)
		tb := make([][]float32, 16)
		for i := range ta {
			ta[i] = base
			tb[i] = b(i)
		}
		return db.FileRecord{NeuralEmbeddings: embeddingsFromTimeline(ta)}, db.FileRecord{NeuralEmbeddings: embeddingsFromTimeline(tb)}
	}

	t.Run("flat noise just above the threshold is rejected", func(t *testing.T) {
		// norm 0.9025: above 0.90 but no frame reaches the peak bar (0.905) nor the strong average (0.91)
		noise := makeUnitVecDim(dim, 0.805)
		a, b := timelines(func(int) []float32 { return noise })
		if isDup, score := e.isDuplicate(&a, &b, cfg); isDup {
			t.Fatalf("flat noise should be rejected, got dup with score %v", score)
		}
	})

	t.Run("clearly high average passes without peaks", func(t *testing.T) {
		high := makeUnitVecDim(dim, 0.83) // norm 0.915 >= 0.91
		a, b := timelines(func(int) []float32 { return high })
		if isDup, score := e.isDuplicate(&a, &b, cfg); !isDup {
			t.Fatalf("strong average should pass, got score %v", score)
		}
	})

	t.Run("cross-quality duplicate below the threshold passes on peak frames", func(t *testing.T) {
		blur := makeUnitVecDim(dim, 0.74)  // norm 0.870
		sharp := makeUnitVecDim(dim, 0.85) // norm 0.925 >= peak bar 0.905
		a, b := timelines(func(i int) []float32 {
			if i%4 == 0 {
				return sharp
			}
			return blur
		})
		isDup, score := e.isDuplicate(&a, &b, cfg)
		if !isDup {
			t.Fatalf("expected cross-quality match, got false with score %v", score)
		}
		if score >= 0.90 {
			t.Fatalf("score should stay honest and below the threshold, got %v", score)
		}
	})

	t.Run("far below the threshold is rejected even with peaks", func(t *testing.T) {
		low := makeUnitVecDim(dim, 0.55) // norm 0.775
		sharp := makeUnitVecDim(dim, 0.85)
		a, b := timelines(func(i int) []float32 {
			if i < 4 {
				return sharp
			}
			return low
		})
		if isDup, score := e.isDuplicate(&a, &b, cfg); isDup {
			t.Fatalf("average far below threshold must be rejected, score %v", score)
		}
	})
}
