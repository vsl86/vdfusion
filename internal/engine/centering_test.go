package engine

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"vdfusion/internal/config"
	"vdfusion/internal/db"
	"vdfusion/internal/neural"
)

type centerLog struct {
	mu   sync.Mutex
	logs []string
}

func (c *centerLog) BroadcastProgress(int, int, string, string, float64, float64) {}
func (c *centerLog) BroadcastResultsUpdated(string, int)                          {}
func (c *centerLog) BroadcastLog(_, m string)                                     { c.mu.Lock(); c.logs = append(c.logs, m); c.mu.Unlock() }
func (c *centerLog) has(sub string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, l := range c.logs {
		if strings.Contains(l, sub) {
			return true
		}
	}
	return false
}

func normalized(v []float32) []float32 {
	var n float64
	for _, x := range v {
		n += float64(x) * float64(x)
	}
	out := make([]float32, len(v))
	for i, x := range v {
		out[i] = x / float32(math.Sqrt(n))
	}
	return out
}

func gaussian(r *rand.Rand, dim int) []float32 {
	v := make([]float32, dim)
	for i := range v {
		v[i] = float32(r.NormFloat64())
	}
	return normalized(v)
}

// A library where every video shares a strong common look (like one studio's footage): raw cosine
// calls everything similar, but only the planted copies are really the same video.
func commonLookLibrary(t *testing.T, videos int) (*db.Database, []db.FileRecord) {
	t.Helper()
	r := rand.New(rand.NewSource(21))
	common := gaussian(r, 384)
	d, err := db.New(filepath.Join(t.TempDir(), "lib.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := d.SetNeuralModel(neural.ModelDINOv2Small); err != nil {
		t.Fatal(err)
	}
	size := int64(1000)
	store := func(path string, frames [][]float32) {
		size++
		if err := d.UpsertFile(path, size, 5, 60, 640, 480, []uint64{1}, "h264", 0, 25, nil); err != nil {
			t.Fatal(err)
		}
		if err := d.UpdateNeuralEmbeddings(path, neural.PackEmbeddings(frames)); err != nil {
			t.Fatal(err)
		}
	}
	for v := 0; v < videos; v++ {
		orig := make([][]float32, 23)
		copyOf := make([][]float32, 23)
		for i := range orig {
			f := make([]float32, 384)
			u := gaussian(r, 384)
			for j := range f {
				f[j] = 0.9*common[j] + 0.436*u[j]
			}
			orig[i] = normalized(f)
			g := make([]float32, 384)
			noise := gaussian(r, 384)
			for j := range g {
				g[j] = orig[i][j] + 0.02*noise[j]
			}
			copyOf[i] = normalized(g)
		}
		store(fmt.Sprintf("/lib/v%02d_a.mp4", v), orig)
		store(fmt.Sprintf("/lib/v%02d_b.mp4", v), copyOf)
	}
	recs, err := d.GetAllFiles()
	if err != nil {
		t.Fatal(err)
	}
	return d, recs
}

func TestCenteringIsolatesRealCopiesWhenEverythingLooksAlike(t *testing.T) {
	const videos = 25 // 50 files x 23 frames: enough frames for a stable library mean
	d, recs := commonLookLibrary(t, videos)
	cfg := config.Settings{Percent: 90, PercentDurationDifference: 20, Concurrency: 4, NeuralModel: neural.ModelDINOv2Small}

	run := func(center bool) ([]DuplicateGroup, *centerLog) {
		c := cfg
		c.CenterEmbeddings = center
		rep := &centerLog{}
		groups := NewComparisonEngine(d).Compare(context.Background(), append([]db.FileRecord(nil), recs...), nil, c, rep)
		return groups, rep
	}

	raw, _ := run(false)
	biggest := 0
	for _, g := range raw {
		biggest = max(biggest, len(g.Files))
	}
	if biggest <= 2 {
		t.Fatalf("test premise broken: without centering everything should look alike, but the biggest group has %d files", biggest)
	}

	centered, rep := run(true)
	if !rep.has("centered on the library mean") {
		t.Error("the log should say centering was applied")
	}
	if len(centered) != videos {
		t.Fatalf("want %d groups (one per planted copy), got %d", videos, len(centered))
	}
	for _, g := range centered {
		if len(g.Files) != 2 {
			t.Fatalf("group should be a pair, got %d files", len(g.Files))
		}
		a, b := g.Files[0].Path, g.Files[1].Path
		if a[:len("/lib/v00")] != b[:len("/lib/v00")] {
			t.Errorf("grouped two different videos: %s and %s", a, b)
		}
	}
}

func TestCenteringIsSkippedWhenTheLibraryIsTooSmall(t *testing.T) {
	d, recs := commonLookLibrary(t, 3) // 6 files x 23 = 138 frames < minCenteringFrames
	rep := &centerLog{}
	cfg := config.Settings{Percent: 90, PercentDurationDifference: 20, Concurrency: 2, NeuralModel: neural.ModelDINOv2Small, CenterEmbeddings: true}
	NewComparisonEngine(d).Compare(context.Background(), recs, nil, cfg, rep)
	if !rep.has("centering skipped") {
		t.Errorf("a too-small library must skip centering and say so, logs: %v", rep.logs)
	}
}

func TestCenterFramesLeavesOtherSizesAlone(t *testing.T) {
	mean := []float32{1, 0, 0}
	odd := []float32{1, 2, 3, 4}
	out := centerFrames([][]float32{{2, 0, 0}, odd}, mean)
	if len(out[1]) != 4 || out[1][3] != 4 {
		t.Errorf("a frame of another size must be returned unchanged so the mismatch stays visible: %v", out[1])
	}
	if n := out[0][0]*out[0][0] + out[0][1]*out[0][1] + out[0][2]*out[0][2]; math.Abs(float64(n)-1) > 1e-6 {
		t.Errorf("centered frames must be unit length, norm^2 = %v", n)
	}
}
