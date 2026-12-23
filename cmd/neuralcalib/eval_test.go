package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vdfusion/internal/db"
	"vdfusion/internal/neural"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestAUC(t *testing.T) {
	if got := auc([]float64{0.9, 0.8}, []float64{0.1, 0.2}); !near(got, 1) {
		t.Errorf("perfect separation: %v", got)
	}
	if got := auc([]float64{0.1, 0.2}, []float64{0.9, 0.8}); !near(got, 0) {
		t.Errorf("inverted: %v", got)
	}
	if got := auc([]float64{0.5, 0.5}, []float64{0.5, 0.5}); !near(got, 0.5) {
		t.Errorf("all ties should be a coin flip: %v", got)
	}
	// 3 positives vs 2 negatives: wins 5 of 6 -> 5/6
	if got := auc([]float64{0.9, 0.7, 0.3}, []float64{0.5, 0.2}); !near(got, 5.0/6.0) {
		t.Errorf("mixed: %v", got)
	}
}

func TestFPRAtRecall(t *testing.T) {
	pos := []float64{0.95, 0.9, 0.85, 0.8, 0.5} // keeping 80% of positives means threshold 0.8
	neg := []float64{0.9, 0.82, 0.7, 0.4}
	if got := fprAtRecall(pos, neg, 0.8); !near(got, 0.5) {
		t.Errorf("fpr = %v, want 0.5 (two of four negatives at or above 0.8)", got)
	}
	if got := fprAtRecall(nil, neg, 0.95); got != 0 {
		t.Errorf("no positives must not panic or report a rate, got %v", got)
	}
}

func TestLabelPair(t *testing.T) {
	exists := func(gone ...string) func(string) bool {
		return func(p string) bool {
			for _, g := range gone {
				if g == p {
					return false
				}
			}
			return true
		}
	}
	ignored := func(a, b string) bool { return a == "ha" && b == "hb" }
	p := pairRec{A: "/a", B: "/b", HA: "ha", HB: "hb"}

	if got := labelPair(p, exists("/b"), ignored); got != positive {
		t.Errorf("one copy deleted should be positive, got %v", got)
	}
	if got := labelPair(p, exists(), ignored); got != negative {
		t.Errorf("both kept and newly ignored should be negative, got %v", got)
	}
	if got := labelPair(p, exists("/a", "/b"), ignored); got != unlabeled {
		t.Errorf("both gone is ambiguous, got %v", got)
	}
	if got := labelPair(p, exists(), func(string, string) bool { return false }); got != unlabeled {
		t.Errorf("untouched pair must stay unlabeled, got %v", got)
	}
}

func unitVec(r *rand.Rand, dim int) []float32 {
	v := make([]float32, dim)
	var n float64
	for i := range v {
		v[i] = float32(r.NormFloat64())
		n += float64(v[i]) * float64(v[i])
	}
	for i := range v {
		v[i] /= float32(math.Sqrt(n))
	}
	return v
}

func noisy(r *rand.Rand, v []float32) []float32 {
	out := make([]float32, len(v))
	var n float64
	for i := range v {
		out[i] = v[i] + float32(r.NormFloat64()*0.01)
		n += float64(out[i]) * float64(out[i])
	}
	for i := range out {
		out[i] /= float32(math.Sqrt(n))
	}
	return out
}

func timeline(r *rand.Rand) [][]float32 {
	out := make([][]float32, 6)
	for i := range out {
		out[i] = unitVec(r, 16)
	}
	return out
}

func perturbTimeline(r *rand.Rand, t [][]float32) [][]float32 {
	out := make([][]float32, len(t))
	for i := range t {
		out[i] = noisy(r, t[i])
	}
	return out
}

// An end-to-end run on a synthetic library where DINOv2 agrees with the reviewer and CLIP
// disagrees, to prove labels, per-model scoring and metrics all point the right way.
func TestRunEvalEndToEnd(t *testing.T) {
	r := rand.New(rand.NewSource(11))
	dir := t.TempDir()
	prePath, postPath := filepath.Join(dir, "pre.db"), filepath.Join(dir, "post.db")

	type file struct {
		path     string
		size     int64
		dino, cl [][]float32
	}
	var files []file
	var pairs []pairRec
	size := int64(1000)
	addPair := func(name string, duplicate bool) (a, b file) {
		base := timeline(r)
		other := timeline(r)
		mk := func(suffix string, dino, clip [][]float32) file {
			size++
			return file{path: fmt.Sprintf("/lib/%s_%s.mp4", name, suffix), size: size, dino: dino, cl: clip}
		}
		if duplicate { // DINOv2 sees the match; CLIP does not
			a = mk("a", base, timeline(r))
			b = mk("b", perturbTimeline(r, base), timeline(r))
		} else { // DINOv2 sees different videos; CLIP thinks they match
			a = mk("a", base, other)
			b = mk("b", timeline(r), perturbTimeline(r, other))
		}
		files = append(files, a, b)
		return a, b
	}

	var deleted []string
	var ignored [][2]file
	for i := 0; i < 3; i++ {
		a, b := addPair(fmt.Sprintf("dup%d", i), true)
		deleted = append(deleted, b.path)
		pairs = append(pairs, pairRec{A: a.path, B: b.path})
	}
	for i := 0; i < 3; i++ {
		a, b := addPair(fmt.Sprintf("nomatch%d", i), false)
		ignored = append(ignored, [2]file{a, b})
		pairs = append(pairs, pairRec{A: a.path, B: b.path})
	}
	ua, ub := addPair("unreviewed", false) // never reviewed: must be left out
	pairs = append(pairs, pairRec{A: ua.path, B: ub.path})

	build := func(path string, keep func(file) bool, both bool) {
		d, err := db.New(path)
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		for _, f := range files {
			if !keep(f) {
				continue
			}
			if err := d.UpsertFile(f.path, f.size, 7, 60, 640, 480, []uint64{1}, "h264", 0, 25, nil); err != nil {
				t.Fatal(err)
			}
			if both {
				if err := d.SetNeuralModel(neural.ModelCLIPViTB32); err != nil {
					t.Fatal(err)
				}
				if err := d.UpdateNeuralEmbeddings(f.path, neural.PackEmbeddings(f.cl)); err != nil {
					t.Fatal(err)
				}
			}
			if err := d.SetNeuralModel(neural.ModelDINOv2Small); err != nil {
				t.Fatal(err)
			}
			if err := d.UpdateNeuralEmbeddings(f.path, neural.PackEmbeddings(f.dino)); err != nil {
				t.Fatal(err)
			}
		}
		if !both { // the post-review database: record what the reviewer ignored
			for _, pr := range ignored {
				var hashes []string
				for _, f := range pr {
					rec, err := d.GetFileByPath(f.path)
					if err != nil || rec == nil {
						t.Fatalf("file missing in post db: %s", f.path)
					}
					hashes = append(hashes, rec.GetIdentifierHash())
				}
				if err := d.AddIgnoredGroup("not a match", hashes); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	build(prePath, func(file) bool { return true }, true)
	build(postPath, func(f file) bool {
		for _, d := range deleted {
			if f.path == d {
				return false
			}
		}
		return true
	}, false)

	// hashes for the export come from the pre database
	pre, err := db.New(prePath)
	if err != nil {
		t.Fatal(err)
	}
	for i := range pairs {
		a, _ := pre.GetFileByPath(pairs[i].A)
		b, _ := pre.GetFileByPath(pairs[i].B)
		pairs[i].HA, pairs[i].HB = a.GetIdentifierHash(), b.GetIdentifierHash()
	}
	pre.Close()
	raw, _ := json.Marshal(pairs)
	pairsPath := filepath.Join(dir, "pairs.json")
	if err := os.WriteFile(pairsPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	metrics, err := runEval(prePath, postPath, pairsPath, []string{neural.ModelCLIPViTB32, neural.ModelDINOv2Small}, &out)
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "confirmed duplicates: 3 | marked not-a-match: 3 | unreviewed: 1") {
		t.Errorf("labels wrong:\n%s", out.String())
	}
	byModel := map[string]modelMetrics{}
	for _, m := range metrics {
		byModel[m.Model] = m
	}
	if m := byModel[neural.ModelDINOv2Small]; m.Positives != 3 || m.Negatives != 3 || !near(m.AUC, 1) {
		t.Errorf("DINOv2 agrees with the reviewer, want 3/3 pairs and AUC 1, got %+v", m)
	}
	if m := byModel[neural.ModelCLIPViTB32]; !near(m.AUC, 0) {
		t.Errorf("CLIP disagrees with the reviewer, want AUC 0, got %+v", m)
	}
}

func TestRunEvalNeedsBothKindsOfLabels(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"pre.db", "post.db"} {
		d, err := db.New(filepath.Join(dir, n))
		if err != nil {
			t.Fatal(err)
		}
		d.Close()
	}
	pairs := filepath.Join(dir, "pairs.json")
	if err := os.WriteFile(pairs, []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := runEval(filepath.Join(dir, "pre.db"), filepath.Join(dir, "post.db"), pairs, []string{"clip-vit-b32"}, &bytes.Buffer{}); err == nil {
		t.Fatal("expected an error when there is nothing to compare")
	}
}

// With the blacklist as the negatives and an export of confirmed duplicates as the positives,
// a single database is enough.
func TestRunEvalKnownUsesBlacklistAsNegatives(t *testing.T) {
	r := rand.New(rand.NewSource(5))
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "lib.db")
	d, err := db.New(dbPath)
	if err != nil {
		t.Fatal(err)
	}

	size := int64(2000)
	store := func(path string, dino, clip [][]float32) string {
		size++
		if err := d.UpsertFile(path, size, 9, 60, 640, 480, []uint64{1}, "h264", 0, 25, nil); err != nil {
			t.Fatal(err)
		}
		for _, m := range []struct {
			id string
			e  [][]float32
		}{{neural.ModelCLIPViTB32, clip}, {neural.ModelDINOv2Small, dino}} {
			if err := d.SetNeuralModel(m.id); err != nil {
				t.Fatal(err)
			}
			if err := d.UpdateNeuralEmbeddings(path, neural.PackEmbeddings(m.e)); err != nil {
				t.Fatal(err)
			}
		}
		rec, err := d.GetFileByPath(path)
		if err != nil || rec == nil {
			t.Fatalf("missing %s", path)
		}
		return rec.GetIdentifierHash()
	}

	var positives []pairRec
	for i := 0; i < 3; i++ { // real duplicates: DINOv2 sees them, CLIP does not
		base := timeline(r)
		pa, pb := fmt.Sprintf("/lib/dup%d_a.mp4", i), fmt.Sprintf("/lib/dup%d_b.mp4", i)
		ha := store(pa, base, timeline(r))
		hb := store(pb, perturbTimeline(r, base), timeline(r))
		positives = append(positives, pairRec{A: pa, B: pb, HA: ha, HB: hb})
	}
	for i := 0; i < 4; i++ { // blacklisted false matches: CLIP thinks they match
		other := timeline(r)
		ha := store(fmt.Sprintf("/lib/bad%d_a.mp4", i), timeline(r), other)
		hb := store(fmt.Sprintf("/lib/bad%d_b.mp4", i), timeline(r), perturbTimeline(r, other))
		if err := d.AddIgnoredGroup("not a match", []string{ha, hb}); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.SetNeuralModel(neural.ModelDINOv2Small); err != nil {
		t.Fatal(err)
	}
	d.Close()

	raw, _ := json.Marshal(positives)
	posPath := filepath.Join(dir, "positives.json")
	if err := os.WriteFile(posPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	metrics, err := runEvalKnown(dbPath, posPath, []string{neural.ModelCLIPViTB32, neural.ModelDINOv2Small}, &out)
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "confirmed duplicates: 3 | known false matches (from the blacklist): 4") {
		t.Errorf("wrong label counts:\n%s", out.String())
	}
	by := map[string]modelMetrics{}
	for _, m := range metrics {
		by[m.Model] = m
	}
	if m := by[neural.ModelDINOv2Small]; m.Positives != 3 || m.Negatives != 4 || !near(m.AUC, 1) {
		t.Errorf("DINOv2 should separate perfectly, got %+v", m)
	}
	if m := by[neural.ModelCLIPViTB32]; !near(m.AUC, 0) {
		t.Errorf("CLIP is inverted here, got %+v", m)
	}
}
