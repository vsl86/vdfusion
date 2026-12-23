package engine

import (
	"context"
	"fmt"
	"log"
	"math"
	"math/bits"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"vdfusion/internal/config"
	"vdfusion/internal/db"
	"vdfusion/internal/media"
	"vdfusion/internal/neural"
)

type ComparisonEngine struct {
	db       *db.Database
	embCache sync.Map

	// center is the library's mean frame while a Compare with centering is running (nil otherwise).
	center []float32

	peakOff bool // tools/tests: decide on the average score alone, as before peak-frame verification

	edgeHook func(a, b *db.FileRecord, score float64) // tools/tests: called for every accepted pair

	// slackValue is the cross-quality slack for the model in use, resolved at the start of Compare.
	slackValue    float64
	slackOverride *float64 // tools/tests: replaces the model's slack
	clusterCap    int      // tools/tests: replaces defaultClusterCap (<= 0 keeps the default)
}

const defaultClusterCap = 500

// SetTuning lets tools and tests override the cross-quality slack (negative keeps the
// default) and the largest connected cluster that is grouped (<= 0 keeps the default).
func (e *ComparisonEngine) SetTuning(slack float64, clusterCap int) {
	e.slackOverride = nil
	if slack >= 0 {
		e.slackOverride = &slack
	}
	e.clusterCap = clusterCap
}

// SetEdgeHook reports every pair the comparison accepts, with its score. Calls are serialised.
func (e *ComparisonEngine) SetEdgeHook(h func(a, b *db.FileRecord, score float64)) {
	e.edgeHook = h
}

func (e *ComparisonEngine) slack() float64 {
	if e.slackOverride != nil {
		return *e.slackOverride
	}
	return e.slackValue
}

// resolveSlack picks the cross-quality slack for the model in use.
func (e *ComparisonEngine) resolveSlack(cfg config.Settings) float64 {
	modelID := cfg.NeuralModel
	if modelID == "" && e.db != nil {
		modelID = e.db.GetNeuralModel()
	}
	if spec, err := neural.GetModelSpec(modelID); err == nil {
		return spec.CrossQualitySlack
	}
	return defaultCrossQualitySlack
}

// SetPeakVerification toggles the peak-frame rules; it exists so tools can measure their effect.
func (e *ComparisonEngine) SetPeakVerification(enabled bool) {
	e.peakOff = !enabled
}

func NewComparisonEngine(d ...*db.Database) *ComparisonEngine {
	e := &ComparisonEngine{slackValue: defaultCrossQualitySlack}
	if len(d) > 0 {
		e.db = d[0]
	}
	return e
}

func (e *ComparisonEngine) SetDatabase(d *db.Database) {
	e.db = d
}

// PHashScore returns the comparison's perceptual-hash similarity of two hash sequences in [0,1].
func PHashScore(a, b []uint64) float64 {
	return (&ComparisonEngine{}).phashSimilarity(&db.FileRecord{PHashV2s: a}, &db.FileRecord{PHashV2s: b})
}

// PairScore returns the trim-tolerant similarity of two embedding timelines on the same
// [0,1] scale the comparison itself uses. ok is false when the timelines cannot be compared.
func PairScore(a, b [][]float32) (score float64, ok bool) {
	m, ok := (&ComparisonEngine{}).neuralSimilarity(a, b, 1.0)
	if !ok {
		return 0, false
	}
	return (m.avg + 1.0) / 2.0, true
}

const (
	centeringSampleFiles = 2000 // files averaged to estimate the library's mean frame
	minCenteringFrames   = 1000 // below this the mean is too noisy to be worth subtracting
)

// centerFrames returns unit-length copies of frames with mean subtracted. Frames of a different
// size are returned untouched so the size mismatch is still visible downstream.
func centerFrames(frames [][]float32, mean []float32) [][]float32 {
	out := make([][]float32, len(frames))
	for i, f := range frames {
		if len(f) != len(mean) {
			out[i] = f
			continue
		}
		v := make([]float32, len(f))
		var norm float64
		for j := range f {
			d := f[j] - mean[j]
			v[j] = d
			norm += float64(d) * float64(d)
		}
		if norm > 1e-12 {
			inv := float32(1 / math.Sqrt(norm))
			for j := range v {
				v[j] *= inv
			}
		}
		out[i] = v
	}
	return out
}

func (e *ComparisonEngine) getOrLoadEmbeddings(r *db.FileRecord) [][]float32 {
	if len(r.NeuralEmbeddings) > 0 {
		if e.center == nil {
			return r.NeuralEmbeddings
		}
		if r.ID != 0 {
			if cached, ok := e.embCache.Load(r.ID); ok {
				return cached.([][]float32)
			}
		}
		c := centerFrames(r.NeuralEmbeddings, e.center)
		if r.ID != 0 {
			e.embCache.Store(r.ID, c)
		}
		return c
	}
	if e.db == nil {
		return nil
	}
	if cached, ok := e.embCache.Load(r.ID); ok {
		return cached.([][]float32)
	}
	embs, err := e.db.GetNeuralEmbeddingsByID(r.ID)
	if err != nil || len(embs) == 0 {
		e.embCache.Store(r.ID, [][]float32(nil))
		return nil
	}
	if e.center != nil {
		embs = centerFrames(embs, e.center)
	}
	e.embCache.Store(r.ID, embs)
	return embs
}

func (e *ComparisonEngine) Compare(ctx context.Context, records []db.FileRecord, ignoredGroups []db.IgnoredGroup, cfg config.Settings, reporter ProgressReporter) []DuplicateGroup {
	if len(records) < 2 {
		return nil
	}

	if ctx.Err() != nil {
		return nil
	}

	// Reset per-scan embedding cache so switching neural models between scans
	// never serves vectors from a previously active model.
	e.embCache = sync.Map{}

	e.slackValue = e.resolveSlack(cfg)

	e.center = nil
	defer func() { e.center = nil }()
	if cfg.CenterEmbeddings && e.db != nil {
		mean, frames, err := e.db.SampleNeuralMean(centeringSampleFiles)
		switch {
		case err != nil:
			log.Printf("ComparisonEngine: centering skipped: %v", err)
		case frames < minCenteringFrames:
			if reporter != nil {
				reporter.BroadcastLog("warning", fmt.Sprintf("Comparison: centering skipped, only %d frames to estimate the library mean from", frames))
			}
		default:
			e.center = mean
			if reporter != nil {
				reporter.BroadcastLog("info", fmt.Sprintf("Comparison: embeddings centered on the library mean (%d frames sampled)", frames))
			}
		}
	}

	ignoredPairs := make(map[string]map[string]bool)
	for _, ig := range ignoredGroups {
		for i := 0; i < len(ig.IdentifierHashes); i++ {
			for j := i + 1; j < len(ig.IdentifierHashes); j++ {
				p1 := ig.IdentifierHashes[i]
				p2 := ig.IdentifierHashes[j]
				if ignoredPairs[p1] == nil {
					ignoredPairs[p1] = make(map[string]bool)
				}
				if ignoredPairs[p2] == nil {
					ignoredPairs[p2] = make(map[string]bool)
				}
				ignoredPairs[p1][p2] = true
				ignoredPairs[p2][p1] = true
			}
		}
	}

	sort.Slice(records, func(i, j int) bool {
		return records[i].Duration < records[j].Duration
	})

	parent := make([]int, len(records))
	for i := range parent {
		parent[i] = i
	}

	var find func(int) int
	find = func(i int) int {
		if parent[i] == i {
			return i
		}
		parent[i] = find(parent[i])
		return parent[i]
	}

	union := func(i, j int) {
		rootI := find(i)
		rootJ := find(j)
		if rootI != rootJ {
			parent[rootI] = rootJ
		}
	}

	adj := make(map[int][]int)
	edges := make(chan matchEdge, 65536)
	var aggWG sync.WaitGroup
	aggWG.Add(1)
	go func() {
		defer aggWG.Done()
		for {
			select {
			case p, ok := <-edges:
				if !ok {
					return
				}
				i, j := p.i, p.j
				if e.edgeHook != nil {
					e.edgeHook(&records[i], &records[j], p.score)
				}
				adj[i] = append(adj[i], j)
				adj[j] = append(adj[j], i)
				union(i, j)
			case <-ctx.Done():
				return
			}
		}
	}()

	workers := cfg.Concurrency
	if workers <= 0 {
		workers = 4
	}

	missingHashes := 0
	for _, r := range records {
		if len(r.PHashV2s) == 0 {
			missingHashes++
		}
	}
	if missingHashes > 0 {
		msg := fmt.Sprintf("Data Health: %d files skipped (missing hashes)", missingHashes)
		log.Printf("ComparisonEngine: %s", msg)
		if reporter != nil {
			reporter.BroadcastLog("warning", msg)
		}
	}

	var totalPairs int64
	right := 0
	for left := 0; left < len(records); left++ {
		maxT := e.getDurationTolerance(records[left].Duration, cfg)
		if right <= left {
			right = left + 1
		}
		for right < len(records) && records[right].Duration-records[left].Duration <= maxT {
			right++
		}
		totalPairs += int64(right - left - 1)
	}

	if totalPairs == 0 {
		// Just report files if no pairs to compare
		totalPairs = int64(len(records))
	}

	var wg sync.WaitGroup
	var processed int64 // We'll count completed pairs for progress
	cstats := make([]counters, workers)

	doneCh := make(chan struct{})
	comparisonStartTime := time.Now()
	go func() {
		t := time.NewTicker(250 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				if reporter != nil {
					cur := atomic.LoadInt64(&processed)
					elapsed := time.Since(comparisonStartTime).Seconds()
					eta := 0.0
					if elapsed > 0.5 && cur > 0 {
						rate := float64(cur) / elapsed
						eta = float64(totalPairs-cur) / rate
					}
					reporter.BroadcastProgress(int(cur), int(totalPairs), "comparing", "", elapsed, eta)
				}
			case <-doneCh:
				return
			case <-ctx.Done():
				return
			}
		}
	}()

	for w := 0; w < workers; w++ {
		wg.Add(1)
		wi := w
		go func() {
			defer wg.Done()
			local := &cstats[wi]
			for i := wi; i < len(records); i += workers {
				select {
				case <-ctx.Done():
					return
				default:
				}

				r := &records[i]
				maxTolerance := e.getDurationTolerance(r.Duration, cfg)

				pairsProcessedInLoop := 0
				for j := i + 1; j < len(records); j++ {
					comp := &records[j]
					diffSeconds := comp.Duration - r.Duration
					if diffSeconds > maxTolerance {
						break
					}
					e.comparePair(r, comp, i, j, maxTolerance, ignoredPairs, local, edges, cfg)
					pairsProcessedInLoop++
				}
				atomic.AddInt64(&processed, int64(pairsProcessedInLoop))
			}
		}()
	}
	wg.Wait()
	close(edges)
	aggWG.Wait()
	close(doneCh)

	if ctx.Err() != nil {
		return nil
	}

	// Reset per-scan embedding cache so switching neural models between scans
	// never serves vectors from a previously active model.
	e.embCache = sync.Map{}

	totalComp := 0
	totalSkipD := 0
	totalSkipH := 0
	var maxSim float64
	for _, s := range cstats {
		totalComp += s.comp
		totalSkipD += s.skipD
		totalSkipH += s.skipH
		if s.maxSim > maxSim {
			maxSim = s.maxSim
		}
	}
	totalNeuralComp := 0
	totalNeuralGateSkip := 0
	totalDimMismatch := 0
	for _, s := range cstats {
		totalNeuralComp += s.neuralComp
		totalNeuralGateSkip += s.neuralGateSkip
		totalDimMismatch += s.dimMismatch
	}
	activeModel := cfg.NeuralModel
	if activeModel == "" && e.db != nil {
		activeModel = e.db.GetNeuralModel()
	}
	if activeModel == "" {
		activeModel = neural.DefaultModelID
	}
	statsMsg := fmt.Sprintf("Comparison Stats: Performed=%d, Neural=%d (Model=%s), NeuralGateSkip=%d, DimMismatch=%d, SkipDuration=%d, SkipHash=%d, MaxSimFound=%.1f%%", totalComp, totalNeuralComp, activeModel, totalNeuralGateSkip, totalDimMismatch, totalSkipD, totalSkipH, maxSim*100.0)
	log.Printf("%s", statsMsg)
	if reporter != nil {
		reporter.BroadcastLog("info", statsMsg)
	}

	clusters := make(map[int][]int)
	for i := range records {
		root := find(i)
		clusters[root] = append(clusters[root], i)
	}

	var results []DuplicateGroup
	largestCluster := 0
	defer func() {
		if reporter != nil {
			reporter.BroadcastLog("info", fmt.Sprintf("Comparison: largest connected cluster = %d files", largestCluster))
		}
	}()
	for _, cluster := range clusters {
		if len(cluster) < 2 {
			continue
		}

		largestCluster = max(largestCluster, len(cluster))
		clusterLimit := e.clusterCap
		if clusterLimit <= 0 {
			clusterLimit = defaultClusterCap
		}
		if len(cluster) > clusterLimit {
			log.Printf("ComparisonEngine: Cap reached for cluster of size %d.", len(cluster))
			cluster = cluster[:clusterLimit]
		}

		hasIgnored := false
		for idx1 := 0; idx1 < len(cluster); idx1++ {
			for idx2 := idx1 + 1; idx2 < len(cluster); idx2++ {
				i, j := cluster[idx1], cluster[idx2]
				hI, hJ := records[i].GetIdentifierHash(), records[j].GetIdentifierHash()
				if ignoredPairs[hI] != nil && ignoredPairs[hI][hJ] {
					hasIgnored = true
					break
				}
			}
			if hasIgnored {
				break
			}
		}

		if !hasIgnored {
			g := e.buildGroup(cluster, records, cfg)
			if len(g.Files) >= 2 {
				results = append(results, g)
			}
		} else {
			covered := make(map[int]bool)
			for _, start := range cluster {
				if covered[start] {
					continue
				}
				group := []int{start}
				for _, other := range cluster {
					if start == other {
						continue
					}
					if !slices.Contains(adj[start], other) {
						continue
					}

					conflict := false
					hOther := records[other].GetIdentifierHash()
					for _, inG := range group {
						if ignoredPairs[hOther] != nil && ignoredPairs[hOther][records[inG].GetIdentifierHash()] {
							conflict = true
							break
						}
					}
					if !conflict {
						group = append(group, other)
						covered[other] = true
					}
				}
				if len(group) > 1 {
					covered[start] = true
					g := e.buildGroup(group, records, cfg)
					if len(g.Files) >= 2 {
						results = append(results, g)
					}
				}
			}
		}
	}

	seenGroups := make(map[string]bool)
	var finalResults []DuplicateGroup
	for _, g := range results {
		if !seenGroups[g.ID] {
			seenGroups[g.ID] = true
			finalResults = append(finalResults, g)
		}
	}
	return finalResults
}

type matchEdge struct {
	i, j  int
	score float64
}

type counters struct {
	comp           int
	skipD          int
	skipH          int
	neuralComp     int
	neuralGateSkip int
	dimMismatch    int
	maxSim         float64
	_              [64]byte // keep per-worker counters on separate cache lines
}

func (e *ComparisonEngine) comparePair(r, comp *db.FileRecord, i, j int, maxTol float64, ignoredPairs map[string]map[string]bool, local *counters, edges chan matchEdge, cfg config.Settings) bool {
	diff := math.Abs(comp.Duration - r.Duration)
	hashI := r.GetIdentifierHash()
	hashJ := comp.GetIdentifierHash()
	if ignoredPairs[hashI] != nil && ignoredPairs[hashI][hashJ] {
		return false
	}
	tolB := e.getDurationTolerance(comp.Duration, cfg)
	allowed := math.Min(maxTol, tolB)
	if diff > allowed {
		local.skipD++
		return false
	}
	local.comp++
	isDup, score := e.isDuplicateWithStats(r, comp, cfg, local)
	if score > local.maxSim {
		local.maxSim = score
	}
	if isDup {
		edges <- matchEdge{i: i, j: j, score: score}
		return true
	}
	local.skipH++
	return false
}

func (e *ComparisonEngine) buildGroup(cluster []int, records []db.FileRecord, cfg config.Settings) DuplicateGroup {
	sort.Ints(cluster)
	var fileInfos []FileInfo
	bestIdx := 0
	for i, idx := range cluster {
		r := &records[idx]
		fileInfos = append(fileInfos, FileInfo{
			Path: r.Path, Size: r.Size, Duration: r.Duration, Width: r.Width, Height: r.Height,
			IdentifierHash: r.GetIdentifierHash(), Codec: r.Codec, Bitrate: r.Bitrate, FPS: r.FPS, Similarity: 100.0,
		})
		if fileInfos[i].Size > fileInfos[bestIdx].Size {
			bestIdx = i
		}
	}
	refRecord := &records[cluster[bestIdx]]
	validFiles := []FileInfo{fileInfos[bestIdx]}
	for i := range fileInfos {
		if i == bestIdx {
			continue
		}
		isDup, score := e.isDuplicate(refRecord, &records[cluster[i]], cfg)
		if isDup {
			fi := fileInfos[i]
			fi.Similarity = score * 100.0
			validFiles = append(validFiles, fi)
		}
	}

	if len(validFiles) < 2 {
		return DuplicateGroup{}
	}

	var gID strings.Builder
	for _, fi := range validFiles {
		gID.WriteString(fi.Path)
		gID.WriteString("|")
	}

	return DuplicateGroup{ID: gID.String(), Files: validFiles}
}

func (e *ComparisonEngine) getDurationTolerance(duration float64, cfg config.Settings) float64 {
	tolerance := duration * (cfg.PercentDurationDifference / 100.0)
	if cfg.FilterByDuration {
		if cfg.DurationDifferenceMinSec > 0 {
			tolerance = math.Max(tolerance, cfg.DurationDifferenceMinSec)
		}
		if cfg.DurationDifferenceMaxSec > 0 {
			tolerance = math.Min(tolerance, cfg.DurationDifferenceMaxSec)
		}
	}
	return tolerance
}

func (e *ComparisonEngine) isDuplicate(a, b *db.FileRecord, cfg config.Settings) (bool, float64) {
	return e.isDuplicateWithStats(a, b, cfg, nil)
}

// Pair-decision tuning. Everything is relative to the user's similarity threshold
// (cfg.Percent) so it holds for any embedding model whose scores the user has tuned
// that threshold against (CLIP, DINOv2, ...). At the default 96% these reproduce the
// values originally calibrated on CLIP: peak 96.5%, strong average 97.0%, floor 94.0%.
const (
	peakMargin               = 0.005 // a frame is a "peak" when its normalised score >= required + peakMargin
	strongAvgMargin          = 0.010 // an average this far above required needs no peak frames
	defaultCrossQualitySlack = 0.020 // used when the model is unknown; models set their own (neural.ModelSpec)
	peakWaiverAbove          = 0.965 // at thresholds this strict the average alone is trusted
)

// peakCosine converts the peak bar from normalised [0,1] score to raw cosine.
func peakCosine(required float64) float64 {
	return math.Min(1.0, 2*(required+peakMargin)-1)
}

func (e *ComparisonEngine) isDuplicateWithStats(a, b *db.FileRecord, cfg config.Settings, local *counters) (bool, float64) {
	required := cfg.Percent / 100.0
	phashScore := e.phashSimilarity(a, b)

	// Neural mode: pHash gate first (when hashes exist), then trim-tolerant
	// cosine similarity. This is tuned for the same underlying video across
	// quality/scale/trim changes, not broad semantic matching.
	gate := cfg.NeuralPhashGate / 100.0
	if gate > 0 && phashScore > 0 && phashScore < gate {
		if local != nil {
			local.neuralGateSkip++
		}
		return false, phashScore
	}

	aEmbs := e.getOrLoadEmbeddings(a)
	bEmbs := e.getOrLoadEmbeddings(b)

	if len(aEmbs) > 0 && len(bEmbs) > 0 && len(aEmbs[0]) != len(bEmbs[0]) && local != nil {
		local.dimMismatch++ // cannot be compared neurally: decided by pHash alone
	}
	if len(aEmbs) > 0 && len(bEmbs) > 0 {
		match, ok := e.neuralSimilarity(aEmbs, bEmbs, peakCosine(required))
		if ok {
			if local != nil {
				local.neuralComp++
			}
			// Normalise from [-1,1] to [0,1] for consistency with pHash scoring.
			normScore := (match.avg + 1.0) / 2.0

			isDup := false
			if e.peakOff || match.overlap < 4 {
				// For very short sequences (1-3 frames), rely strictly on average score.
				isDup = normScore >= required
			} else {
				minRequiredPeaks := min(2, max(1, match.overlap/4))
				strongPeakMin := min(4, max(2, (match.overlap+2)/3))

				if normScore >= required {
					// To avoid flat genre noise (every frame sitting just under the bar),
					// require a clearly higher average, a strict threshold, or enough peak frames.
					if normScore >= required+strongAvgMargin || required > peakWaiverAbove || match.peakCount >= minRequiredPeaks {
						isDup = true
					}
				} else if normScore >= required-e.slack() && match.peakCount >= strongPeakMin {
					// Cross-quality duplicates (e.g. 1440p vs 480p DivX) have compression blur
					// on motion frames lowering the average, but contain multiple sharp peak frames
					// that definitively identify the same scene.
					isDup = true
				}
			}

			return isDup, normScore
		}
	}

	if phashScore == 0 {
		return false, 0
	}
	return phashScore >= required, phashScore
}

var temporalOrderTable [65][]int

func init() {
	for n := 1; n <= 64; n++ {
		order := make([]int, n)
		for i := range order {
			order[i] = i
		}
		sort.Slice(order, func(i, j int) bool {
			return media.VanDerCorput(order[i]+1) < media.VanDerCorput(order[j]+1)
		})
		temporalOrderTable[n] = order
	}
}

func (e *ComparisonEngine) phashSimilarity(a, b *db.FileRecord) float64 {
	n := len(a.PHashV2s)
	m := len(b.PHashV2s)
	if n == 0 || m == 0 {
		return 0
	}
	if n == 1 && m == 1 {
		dist := phashHamming(a.PHashV2s[0], b.PHashV2s[0])
		return 1.0 - (float64(dist) / 64.0)
	}

	leftOrder := temporalSampleOrder(n)
	rightOrder := temporalSampleOrder(m)
	minFrames := min(n, m)
	minOverlap := max(1, minFrames/2)

	var matrix [16][16]float64
	maxN := min(n, 16)
	maxM := min(m, 16)
	for i := 0; i < maxN; i++ {
		for j := 0; j < maxM; j++ {
			dist := phashHamming(a.PHashV2s[i], b.PHashV2s[j])
			matrix[i][j] = 1.0 - (float64(dist) / 64.0)
		}
	}

	best := 0.0
	for offset := -n + 1; offset <= m-1; offset++ {
		total := 0.0
		count := 0
		for li, sourceI := range leftOrder {
			rj := li + offset
			if rj < 0 || rj >= m {
				continue
			}
			if sourceI < 16 && rightOrder[rj] < 16 {
				total += matrix[sourceI][rightOrder[rj]]
			} else {
				dist := phashHamming(a.PHashV2s[sourceI], b.PHashV2s[rightOrder[rj]])
				total += 1.0 - (float64(dist) / 64.0)
			}
			count++
		}
		if count < minOverlap {
			continue
		}
		avg := total / float64(count)
		if avg > best {
			best = avg
		}
	}
	return best
}

type neuralMatch struct {
	avg       float64
	peakCount int
	maxScore  float64
	overlap   int
}

func (e *ComparisonEngine) neuralSimilarity(a, b [][]float32, peakCos float64) (neuralMatch, bool) {
	n := len(a)
	m := len(b)
	if n == 0 || m == 0 || len(a[0]) == 0 || len(a[0]) != len(b[0]) {
		return neuralMatch{}, false
	}
	if n == 1 && m == 1 {
		sim := neural.CosineSimilarity(a[0], b[0])
		peaks := 0
		if sim >= peakCos {
			peaks = 1
		}
		return neuralMatch{avg: sim, peakCount: peaks, maxScore: sim, overlap: 1}, true
	}

	leftOrder := temporalSampleOrder(n)
	rightOrder := temporalSampleOrder(m)
	minFrames := min(n, m)
	minOverlap := max(1, minFrames/2)

	var matrix [16][16]float64
	maxN := min(n, 16)
	maxM := min(m, 16)
	for i := 0; i < maxN; i++ {
		for j := 0; j < maxM; j++ {
			matrix[i][j] = neural.CosineSimilarity(a[i], b[j])
		}
	}

	bestAvg := -2.0
	bestPeakCount := 0
	bestMax := -2.0
	bestOverlap := 0
	found := false

	for offset := -n + 1; offset <= m-1; offset++ {
		total := 0.0
		count := 0
		peakCount := 0
		maxScore := -2.0

		for li, sourceI := range leftOrder {
			rj := li + offset
			if rj < 0 || rj >= m {
				continue
			}
			var sim float64
			if sourceI < 16 && rightOrder[rj] < 16 {
				sim = matrix[sourceI][rightOrder[rj]]
			} else {
				sim = neural.CosineSimilarity(a[sourceI], b[rightOrder[rj]])
			}
			total += sim
			count++
			if sim > maxScore {
				maxScore = sim
			}
			if sim >= peakCos {
				peakCount++
			}
		}
		if count < minOverlap {
			continue
		}
		avg := total / float64(count)
		if avg > bestAvg || (avg == bestAvg && peakCount > bestPeakCount) {
			bestAvg = avg
			bestPeakCount = peakCount
			bestMax = maxScore
			bestOverlap = count
			found = true
		}
	}
	if !found {
		return neuralMatch{}, false
	}
	return neuralMatch{
		avg:       bestAvg,
		peakCount: bestPeakCount,
		maxScore:  bestMax,
		overlap:   bestOverlap,
	}, true
}

func bestTemporalAlignmentScore(n, m int, scoreAt func(i, j int) float64) float64 {
	if n == 0 || m == 0 {
		return 0
	}

	leftOrder := temporalSampleOrder(n)
	rightOrder := temporalSampleOrder(m)
	minFrames := min(n, m)
	minOverlap := max(1, minFrames/2)
	best := 0.0

	// Offset is applied after sorting Van der Corput samples by timestamp. The
	// extraction index order is low-discrepancy, not chronological, so aligning by
	// raw index would compare unrelated timestamps.
	for offset := -n + 1; offset <= m-1; offset++ {
		total := 0.0
		count := 0
		for li, sourceI := range leftOrder {
			rj := li + offset
			if rj < 0 || rj >= m {
				continue
			}
			total += scoreAt(sourceI, rightOrder[rj])
			count++
		}
		if count < minOverlap {
			continue
		}
		avg := total / float64(count)
		if avg > best {
			best = avg
		}
	}

	return best
}

func temporalSampleOrder(n int) []int {
	if n > 0 && n <= 64 {
		return temporalOrderTable[n]
	}
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(i, j int) bool {
		return media.VanDerCorput(order[i]+1) < media.VanDerCorput(order[j]+1)
	})
	return order
}

func phashHamming(a, b uint64) int {
	return phashPopcount(a ^ b)
}

func phashPopcount(b uint64) int {
	return bits.OnesCount64(b)
}
