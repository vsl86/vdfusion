package main

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"strings"

	"vdfusion/internal/db"
	"vdfusion/internal/engine"
)

// pairRec is one pair the comparison accepted, exported before a review session.
type pairRec struct {
	A, B   string  // paths
	HA, HB string  // identifier hashes
	Score  float64 // score under the model that proposed the pair
}

type pairLabel int

const (
	unlabeled pairLabel = iota
	positive            // exactly one copy was deleted afterwards: a confirmed duplicate
	negative            // newly marked "not a match"
)

// labelPair reads the user's review decision for a pair off the database as it is afterwards.
func labelPair(p pairRec, existsAfter func(path string) bool, newlyIgnored func(ha, hb string) bool) pairLabel {
	a, b := existsAfter(p.A), existsAfter(p.B)
	switch {
	case a != b:
		return positive
	case a && b && newlyIgnored(p.HA, p.HB):
		return negative
	}
	return unlabeled
}

// auc is the probability that a random positive outscores a random negative (ties count half).
func auc(pos, neg []float64) float64 {
	if len(pos) == 0 || len(neg) == 0 {
		return 0
	}
	sorted := append([]float64(nil), neg...)
	sort.Float64s(sorted)
	var wins float64
	for _, p := range pos {
		below := sort.SearchFloat64s(sorted, p)                                     // negatives strictly below p
		upTo := sort.Search(len(sorted), func(i int) bool { return sorted[i] > p }) // negatives <= p
		wins += float64(below) + 0.5*float64(upTo-below)
	}
	return wins / (float64(len(pos)) * float64(len(sorted)))
}

// fprAtRecall picks the threshold that keeps the given share of positives and returns
// the share of negatives that still score at or above it (lower is better).
func fprAtRecall(pos, neg []float64, recall float64) float64 {
	if len(pos) == 0 || len(neg) == 0 {
		return 0
	}
	sorted := append([]float64(nil), pos...)
	sort.Float64s(sorted)
	// the epsilon keeps values like (1-0.8)*5 = 0.9999999999999998 from truncating one place too low
	idx := min(int(math.Floor((1-recall)*float64(len(sorted))+1e-9)), len(sorted)-1)
	threshold := sorted[idx]
	above := 0
	for _, n := range neg {
		if n >= threshold {
			above++
		}
	}
	return float64(above) / float64(len(neg))
}

func mean(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	var s float64
	for _, x := range v {
		s += x
	}
	return s / float64(len(v))
}

type modelMetrics struct {
	Model          string
	Positives      int
	Negatives      int
	AUC            float64
	FPRAt95        float64
	FPRAt98        float64
	MeanPositive   float64
	MeanNegative   float64
	PairsWithoutEm int // labeled pairs missing embeddings for this model
}

func groupKey(hashes []string) string {
	h := append([]string(nil), hashes...)
	sort.Strings(h)
	return strings.Join(h, "|")
}

// runEval scores every pair the user labelled during a review under each model and reports how
// well each model's scores separate "real duplicate" from "not a match". pre is the database
// before the review (with every model's embeddings), post the database afterwards.
func runEval(prePath, postPath, pairsPath string, models []string, w io.Writer) ([]modelMetrics, error) {
	raw, err := os.ReadFile(pairsPath)
	if err != nil {
		return nil, err
	}
	var pairs []pairRec
	if err := json.Unmarshal(raw, &pairs); err != nil {
		return nil, err
	}

	pre, err := db.OpenReadOnly(prePath)
	if err != nil {
		return nil, err
	}
	defer pre.Close()
	post, err := db.OpenReadOnly(postPath)
	if err != nil {
		return nil, err
	}
	defer post.Close()

	postFiles, err := post.GetAllFiles()
	if err != nil {
		return nil, err
	}
	exists := make(map[string]bool, len(postFiles))
	for _, f := range postFiles {
		exists[f.Path] = true
	}

	preGroups, err := pre.GetIgnoredGroups()
	if err != nil {
		return nil, err
	}
	seenBefore := map[string]bool{}
	for _, g := range preGroups {
		seenBefore[groupKey(g.IdentifierHashes)] = true
	}
	postGroups, err := post.GetIgnoredGroups()
	if err != nil {
		return nil, err
	}
	newPair := map[string]map[string]bool{}
	for _, g := range postGroups {
		if seenBefore[groupKey(g.IdentifierHashes)] {
			continue
		}
		for i := 0; i < len(g.IdentifierHashes); i++ {
			for j := i + 1; j < len(g.IdentifierHashes); j++ {
				x, y := g.IdentifierHashes[i], g.IdentifierHashes[j]
				if newPair[x] == nil {
					newPair[x] = map[string]bool{}
				}
				if newPair[y] == nil {
					newPair[y] = map[string]bool{}
				}
				newPair[x][y], newPair[y][x] = true, true
			}
		}
	}

	labels := make([]pairLabel, len(pairs))
	var nPos, nNeg int
	for i, p := range pairs {
		labels[i] = labelPair(p, func(path string) bool { return exists[path] }, func(a, b string) bool { return newPair[a][b] })
		switch labels[i] {
		case positive:
			nPos++
		case negative:
			nNeg++
		}
	}
	fmt.Fprintf(w, "pairs exported: %d | confirmed duplicates: %d | marked not-a-match: %d | unreviewed: %d\n",
		len(pairs), nPos, nNeg, len(pairs)-nPos-nNeg)
	if nPos == 0 || nNeg == 0 {
		return nil, fmt.Errorf("need at least one confirmed duplicate and one not-a-match pair to compare models")
	}

	return compareModels(pre, pairs, labels, models, w), nil
}

// compareModels scores the labeled pairs under each model (using the embeddings in pre) and
// reports how well each model separates positives from negatives.
func compareModels(pre *db.Database, pairs []pairRec, labels []pairLabel, models []string, w io.Writer) []modelMetrics {
	// Score each labeled pair under each model.
	scores := make([]map[int]float64, len(models))
	missing := make([]int, len(models))
	for mi, m := range models {
		if m == "phash" { // the perceptual-hash score the comparison already uses as a gate
			scores[mi] = map[int]float64{}
			hashes := map[string][]uint64{}
			hashesOf := func(path string) []uint64 {
				if h, ok := hashes[path]; ok {
					return h
				}
				var h []uint64
				if rec, err := pre.GetFileByPath(path); err == nil && rec != nil {
					h = rec.PHashV2s
				}
				hashes[path] = h
				return h
			}
			for i, p := range pairs {
				if labels[i] == unlabeled {
					continue
				}
				if sc := engine.PHashScore(hashesOf(p.A), hashesOf(p.B)); sc > 0 {
					scores[mi][i] = sc
				} else {
					missing[mi]++
				}
			}
			continue
		}
		pre.UseModelInMemory(m)
		cache := map[string][][]float32{}
		embOf := func(path string) [][]float32 {
			if e, ok := cache[path]; ok {
				return e
			}
			var e [][]float32
			if rec, err := pre.GetFileByPath(path); err == nil && rec != nil {
				e = rec.NeuralEmbeddings
			}
			cache[path] = e
			return e
		}
		scores[mi] = map[int]float64{}
		for i, p := range pairs {
			if labels[i] == unlabeled {
				continue
			}
			if s, ok := engine.PairScore(embOf(p.A), embOf(p.B)); ok {
				scores[mi][i] = s
			} else {
				missing[mi]++
			}
		}
	}

	// Compare on the pairs every model could score, so the models face the same cases.
	var common []int
	for i := range pairs {
		if labels[i] == unlabeled {
			continue
		}
		all := true
		for mi := range models {
			if _, ok := scores[mi][i]; !ok {
				all = false
			}
		}
		if all {
			common = append(common, i)
		}
	}

	var out []modelMetrics
	fmt.Fprintf(w, "scored under every model: %d pairs\n\n", len(common))
	fmt.Fprintf(w, "%-16s %5s %5s %7s %9s %9s %9s %9s\n", "model", "pos", "neg", "AUC", "FPR@95%", "FPR@98%", "mean+", "mean-")
	for mi, m := range models {
		var pos, neg []float64
		for _, i := range common {
			if labels[i] == positive {
				pos = append(pos, scores[mi][i])
			} else {
				neg = append(neg, scores[mi][i])
			}
		}
		mm := modelMetrics{
			Model: m, Positives: len(pos), Negatives: len(neg),
			AUC: auc(pos, neg), FPRAt95: fprAtRecall(pos, neg, 0.95), FPRAt98: fprAtRecall(pos, neg, 0.98),
			MeanPositive: mean(pos), MeanNegative: mean(neg), PairsWithoutEm: missing[mi],
		}
		out = append(out, mm)
		fmt.Fprintf(w, "%-16s %5d %5d %7.3f %8.1f%% %8.1f%% %9.3f %9.3f\n", m, mm.Positives, mm.Negatives, mm.AUC,
			mm.FPRAt95*100, mm.FPRAt98*100, mm.MeanPositive, mm.MeanNegative)
		if mm.PairsWithoutEm > 0 {
			fmt.Fprintf(w, "  (%d labeled pairs had no %s embeddings and were left out)\n", mm.PairsWithoutEm, m)
		}
	}
	// With only a handful of confirmed duplicates, a single AUC is coarse: show each pair.
	var posIdx []int
	for _, i := range common {
		if labels[i] == positive {
			posIdx = append(posIdx, i)
		}
	}
	if len(posIdx) > 0 && len(posIdx) <= 20 {
		fmt.Fprintln(w, "\nconfirmed duplicates, per pair (score, and the share of known-false pairs it outscores):")
		for n, i := range posIdx {
			fmt.Fprintf(w, "  pair %d:", n+1)
			for mi, m := range models {
				below, total := 0, 0
				for _, j := range common {
					if labels[j] == negative {
						total++
						if scores[mi][j] < scores[mi][i] {
							below++
						}
					}
				}
				fmt.Fprintf(w, "  %s %.3f (beats %.1f%%)", m, scores[mi][i], 100*float64(below)/float64(max(total, 1)))
			}
			fmt.Fprintln(w)
		}
	}
	// Do the models make different mistakes? Set each model's bar at its lowest confirmed duplicate
	// (so every known duplicate is kept) and count the false matches that clear it.
	if len(posIdx) > 0 && len(models) >= 2 {
		bar := make([]float64, len(models))
		for mi := range models {
			bar[mi] = 2
			for _, i := range posIdx {
				bar[mi] = math.Min(bar[mi], scores[mi][i])
			}
		}
		var nNeg int
		alone := make([]int, len(models))
		both := 0
		for _, j := range common {
			if labels[j] != negative {
				continue
			}
			nNeg++
			all := true
			for mi := range models {
				if scores[mi][j] >= bar[mi] {
					alone[mi]++
				} else {
					all = false
				}
			}
			if all {
				both++
			}
		}
		fmt.Fprintf(w, "\nbar = each model's lowest confirmed duplicate (keeps all %d known duplicates); false matches that clear it:\n", len(posIdx))
		for mi, m := range models {
			fmt.Fprintf(w, "  %-16s bar %.3f -> %5d of %d (%.1f%%)\n", m, bar[mi], alone[mi], nNeg, 100*float64(alone[mi])/float64(max(nNeg, 1)))
		}
		fmt.Fprintf(w, "  %-16s          -> %5d of %d (%.1f%%)   <- must clear every model's bar\n", "all models", both, nNeg, 100*float64(both)/float64(max(nNeg, 1)))
	}
	fmt.Fprintln(w, "\nAUC: chance a real duplicate outscores a false match (1.0 = perfect, 0.5 = coin flip).")
	fmt.Fprintln(w, "FPR@95%: share of false matches still accepted at a threshold that keeps 95% of real duplicates.")
	return out
}

// runEvalKnown evaluates on a single database that needs no review session: pairs inside the
// blacklist are the negatives, and the exported pairs (confirmed duplicates) are the positives.
func runEvalKnown(dbPath, positivesPath string, models []string, w io.Writer) ([]modelMetrics, error) {
	raw, err := os.ReadFile(positivesPath)
	if err != nil {
		return nil, err
	}
	var positives []pairRec
	if err := json.Unmarshal(raw, &positives); err != nil {
		return nil, err
	}
	d, err := db.OpenReadOnly(dbPath)
	if err != nil {
		return nil, err
	}
	defer d.Close()

	isPositive := map[[2]string]bool{}
	pairs := append([]pairRec(nil), positives...)
	labels := make([]pairLabel, len(pairs))
	for i, p := range positives {
		labels[i] = positive
		isPositive[[2]string{p.HA, p.HB}], isPositive[[2]string{p.HB, p.HA}] = true, true
	}
	negPairs, err := blacklistPairs(d, isPositive)
	if err != nil {
		return nil, err
	}
	nNeg := len(negPairs)
	for _, p := range negPairs {
		pairs = append(pairs, p)
		labels = append(labels, negative)
	}
	fmt.Fprintf(w, "confirmed duplicates: %d | known false matches (from the blacklist): %d\n", len(positives), nNeg)
	if len(positives) == 0 || nNeg == 0 {
		return nil, fmt.Errorf("need at least one confirmed duplicate and one blacklisted pair")
	}
	return compareModels(d, pairs, labels, models, w), nil
}

// blacklistPairs returns every pair of files inside a blacklist group (known false matches),
// skipping pairs listed in exclude.
func blacklistPairs(d *db.Database, exclude map[[2]string]bool) ([]pairRec, error) {
	files, err := d.GetAllFiles()
	if err != nil {
		return nil, err
	}
	pathOf := make(map[string]string, len(files))
	for _, f := range files {
		if _, dup := pathOf[f.IdentifierHash]; !dup {
			pathOf[f.IdentifierHash] = f.Path
		}
	}
	groups, err := d.GetIgnoredGroups()
	if err != nil {
		return nil, err
	}
	var out []pairRec
	seen := map[[2]string]bool{}
	for _, g := range groups {
		var members []string
		for _, h := range g.IdentifierHashes {
			if _, ok := pathOf[h]; ok {
				members = append(members, h)
			}
		}
		for i := 0; i < len(members); i++ {
			for j := i + 1; j < len(members); j++ {
				k := [2]string{members[i], members[j]}
				if seen[k] || exclude[k] || members[i] == members[j] {
					continue
				}
				seen[k], seen[[2]string{k[1], k[0]}] = true, true
				out = append(out, pairRec{A: pathOf[members[i]], B: pathOf[members[j]], HA: members[i], HB: members[j]})
			}
		}
	}
	return out, nil
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	return sorted[min(int(p*float64(len(sorted))), len(sorted)-1)]
}

// describeBlacklist shows how each model scores the pairs the user already rejected, which
// needs no confirmed duplicates: each of these pairs was proposed by a model and judged false.
func describeBlacklist(dbPath string, models []string, w io.Writer) error {
	d, err := db.OpenReadOnly(dbPath)
	if err != nil {
		return err
	}
	defer d.Close()
	pairs, err := blacklistPairs(d, nil)
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "known false matches (blacklisted pairs): %d\n\n", len(pairs))
	fmt.Fprintf(w, "%-16s %7s %6s %6s %6s %6s %6s  share of false matches at or above:\n", "model", "scored", "min", "p25", "median", "p75", "max")
	for _, m := range models {
		marks := []float64{0.80, 0.84, 0.90, 0.95}
		if m == "phash" {
			marks = []float64{0.56, 0.60, 0.62, 0.65, 0.70}
		}
		if m != "phash" {
			d.UseModelInMemory(m)
		}
		cache := map[string][][]float32{}
		embOf := func(path string) [][]float32 {
			if e, ok := cache[path]; ok {
				return e
			}
			var e [][]float32
			if rec, err := d.GetFileByPath(path); err == nil && rec != nil {
				e = rec.NeuralEmbeddings
			}
			cache[path] = e
			return e
		}
		var scores []float64
		for _, p := range pairs {
			if m == "phash" {
				a, _ := d.GetFileByPath(p.A)
				b, _ := d.GetFileByPath(p.B)
				if a != nil && b != nil {
					if sc := engine.PHashScore(a.PHashV2s, b.PHashV2s); sc > 0 {
						scores = append(scores, sc)
					}
				}
				continue
			}
			if sc, ok := engine.PairScore(embOf(p.A), embOf(p.B)); ok {
				scores = append(scores, sc)
			}
		}
		sort.Float64s(scores)
		fmt.Fprintf(w, "%-16s %7d %6.3f %6.3f %6.3f %6.3f %6.3f", m, len(scores), percentile(scores, 0), percentile(scores, 0.25),
			percentile(scores, 0.5), percentile(scores, 0.75), percentile(scores, 0.9999))
		for _, mk := range marks {
			n := 0
			for _, sc := range scores {
				if sc >= mk {
					n++
				}
			}
			fmt.Fprintf(w, "  >=%.2f: %5.1f%%", mk, 100*float64(n)/float64(max(len(scores), 1)))
		}
		fmt.Fprintln(w)
	}
	return nil
}
