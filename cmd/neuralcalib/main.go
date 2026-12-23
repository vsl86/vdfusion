// neuralcalib runs the duplicate comparison over an existing library database,
// read-only, so engine settings (peak-frame rules, cluster cap) can be measured
// on real data instead of guessed. Typical use:
//
//	neuralcalib -db lib.db -peak=false -out base.json
//	neuralcalib -db lib.db -peak=true  -out peak.json
//	neuralcalib -diff base.json peak.json
//	neuralcalib -db lib.db -percent 84 -sweep 0,0.005,0.01,0.02   # accepted pairs per slack
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"vdfusion/internal/config"
	"vdfusion/internal/db"
	"vdfusion/internal/engine"
)

type consoleReporter struct{ lastPct int }

func (c *consoleReporter) BroadcastLog(_, msg string)          { fmt.Println("  log:", msg) }
func (c *consoleReporter) BroadcastResultsUpdated(string, int) {}
func (c *consoleReporter) BroadcastProgress(cur, total int, phase, _ string, _, eta float64) {
	if phase != "comparing" || total <= 0 {
		return
	}
	if pct := cur * 100 / total; pct >= c.lastPct+10 {
		c.lastPct = pct
		fmt.Printf("  comparing %3d%%  (eta %.0fs)\n", pct, eta)
	}
}

func main() {
	var (
		dbPath    = flag.String("db", "", "library database (opened read-only)")
		model     = flag.String("model", "", "neural model id (default: the database's active model)")
		percent   = flag.Float64("percent", 96, "similarity threshold, as in Settings")
		durDiff   = flag.Float64("dur-diff", 20, "allowed duration difference in percent")
		gate      = flag.Float64("gate", 60, "neural pHash gate")
		workers   = flag.Int("workers", runtime.NumCPU(), "comparison workers")
		center    = flag.Bool("center", false, "center embeddings on the library mean before comparing")
		peak      = flag.Bool("peak", true, "use peak-frame verification")
		filterDur = flag.Bool("filter-duration", false, "apply the duration clamp from Settings")
		durMin    = flag.Float64("dur-min", 0, "minimum duration tolerance in seconds (with -filter-duration)")
		durMax    = flag.Float64("dur-max", 0, "maximum duration tolerance in seconds (with -filter-duration)")
		slack     = flag.Float64("slack", -1, "peak-frame cross-quality slack below the threshold (negative = default)")
		capN      = flag.Int("cap", 0, "largest number of files in one group (0 = engine default of 100)")
		exportOut = flag.String("export-pairs", "", "write the pairs the comparison accepts (JSON) before a review session")
		evalPairs = flag.String("eval", "", "score a pair export against the user's review: needs -pre and -post")
		evalKnown = flag.Bool("eval-known", false, "evaluate on one database: blacklisted pairs are the negatives, -positives are the confirmed duplicates")
		importSub = flag.String("import-subset", "", "build a small database from a server-side extraction (JSON lines)")
		blacklist = flag.String("blacklist", "", "blacklist groups (JSON) to recreate with -import-subset")
		miniOut   = flag.String("mini-out", "", "database file to create with -import-subset")
		describe  = flag.Bool("describe-blacklist", false, "show how each model scores the blacklisted (known false) pairs in -db")
		positives = flag.String("positives", "", "pair export (JSON) of confirmed duplicates, for -eval-known")
		prePath   = flag.String("pre", "", "database before the review (all models' embeddings)")
		postPath  = flag.String("post", "", "database after the review")
		models    = flag.String("models", "clip-vit-b32,dinov2-vits14", "models to compare with -eval")
		sweep     = flag.String("sweep", "", "comma-separated slack values: compare accepted pairs across them (implies -no-ignore)")
		noIgnore  = flag.Bool("no-ignore", false, "do not apply the blacklist, and report how many known-false groups resurface")
		lazy      = flag.Bool("lazy", false, "load embeddings per file on demand, like the scanner does, instead of all up front")
		out       = flag.String("out", "", "write resulting groups (JSON) here")
		diff      = flag.Bool("diff", false, "compare two group files given as arguments")
	)
	flag.Parse()

	if *diff {
		if flag.NArg() != 2 {
			fail("usage: neuralcalib -diff a.json b.json")
		}
		runDiff(flag.Arg(0), flag.Arg(1))
		return
	}
	if *importSub != "" {
		if *miniOut == "" {
			fail("-import-subset needs -mini-out")
		}
		if err := importSubset(*importSub, *blacklist, *miniOut, os.Stdout); err != nil {
			fail(err.Error())
		}
		return
	}
	if *describe {
		if *dbPath == "" {
			fail("-describe-blacklist needs -db")
		}
		if err := describeBlacklist(*dbPath, strings.Split(*models, ","), os.Stdout); err != nil {
			fail(err.Error())
		}
		return
	}
	if *evalKnown {
		if *dbPath == "" || *positives == "" {
			fail("-eval-known needs -db and -positives")
		}
		if _, err := runEvalKnown(*dbPath, *positives, strings.Split(*models, ","), os.Stdout); err != nil {
			fail(err.Error())
		}
		return
	}
	if *evalPairs != "" {
		if *prePath == "" || *postPath == "" {
			fail("-eval needs -pre and -post")
		}
		if _, err := runEval(*prePath, *postPath, *evalPairs, strings.Split(*models, ","), os.Stdout); err != nil {
			fail(err.Error())
		}
		return
	}
	if *dbPath == "" {
		fail("-db is required")
	}

	d, err := db.OpenReadOnly(*dbPath)
	if err != nil {
		fail(err.Error())
	}
	defer d.Close()
	if *model == "" {
		*model = d.GetNeuralModel()
	}
	d.UseModelInMemory(*model)

	t0 := time.Now()
	loadRecords := d.GetFilesByPrefixes
	if *lazy {
		loadRecords = d.GetFilesByPrefixesMetadata
	}
	records, err := loadRecords([]string{"/"})
	if err != nil {
		fail(err.Error())
	}
	withEmb := 0
	for _, r := range records {
		if len(r.NeuralEmbeddings) > 0 {
			withEmb++
		}
	}
	fmt.Printf("loaded %d files (%d with %s embeddings) in %.1fs\n", len(records), withEmb, *model, time.Since(t0).Seconds())

	ignored, _ := d.GetIgnoredGroups()
	known := ignored
	if *noIgnore {
		ignored = nil
	}
	cfg := config.Settings{
		Percent:                   *percent,
		PercentDurationDifference: *durDiff,
		FilterByDuration:          *filterDur,
		DurationDifferenceMinSec:  *durMin,
		DurationDifferenceMaxSec:  *durMax,
		NeuralPhashGate:           *gate,
		Concurrency:               *workers,
		NeuralBackendEnabled:      true,
		CenterEmbeddings:          *center,
		NeuralModel:               *model,
	}
	if *sweep != "" {
		runSweep(d, records, cfg, known, *sweep, *capN)
		return
	}
	e := engine.NewComparisonEngine(d)
	e.SetPeakVerification(*peak)
	e.SetTuning(*slack, *capN)
	var exported []pairRec
	if *exportOut != "" {
		e.SetEdgeHook(func(a, b *db.FileRecord, score float64) {
			exported = append(exported, pairRec{A: a.Path, B: b.Path, HA: a.GetIdentifierHash(), HB: b.GetIdentifierHash(), Score: score})
		})
	}

	fmt.Printf("comparing: percent=%.1f peak=%v workers=%d\n", *percent, *peak, *workers)
	t1 := time.Now()
	groups := e.Compare(context.Background(), records, ignored, cfg, &consoleReporter{})
	elapsed := time.Since(t1)

	if *noIgnore {
		reportContamination(groups, records, known)
	}
	if *exportOut != "" {
		b, _ := json.Marshal(exported)
		if err := os.WriteFile(*exportOut, b, 0o600); err != nil {
			fail(err.Error())
		}
		fmt.Printf("exported %d accepted pairs to %s\n", len(exported), *exportOut)
	}

	var result [][]string
	filesInGroups := 0
	for _, g := range groups {
		paths := make([]string, len(g.Files))
		for i, f := range g.Files {
			paths[i] = f.Path
		}
		sort.Strings(paths)
		filesInGroups += len(paths)
		result = append(result, paths)
	}
	sort.Slice(result, func(i, j int) bool { return result[i][0] < result[j][0] })
	fmt.Printf("RESULT groups=%d files_in_groups=%d compare_seconds=%.1f\n", len(result), filesInGroups, elapsed.Seconds())

	if *out != "" {
		b, _ := json.Marshal(result)
		if err := os.WriteFile(*out, b, 0o600); err != nil {
			fail(err.Error())
		}
	}
}

// reportContamination counts result groups that contain at least one pair the user already
// marked as "not a match": a precision proxy that needs no new labels.
func reportContamination(groups []engine.DuplicateGroup, records []db.FileRecord, known []db.IgnoredGroup) {
	hashOf := make(map[string]string, len(records))
	for i := range records {
		hashOf[records[i].Path] = records[i].GetIdentifierHash()
	}
	ignoredOf := map[string][]int{}
	for gi, ig := range known {
		for _, h := range ig.IdentifierHashes {
			ignoredOf[h] = append(ignoredOf[h], gi)
		}
	}
	contaminated, resurfaced := 0, map[int]bool{}
	for _, g := range groups {
		seen := map[int]int{}
		for _, f := range g.Files {
			for _, gi := range ignoredOf[hashOf[f.Path]] {
				seen[gi]++
			}
		}
		bad := false
		for gi, n := range seen {
			if n >= 2 {
				bad = true
				resurfaced[gi] = true
			}
		}
		if bad {
			contaminated++
		}
	}
	fmt.Printf("CONTAMINATION groups=%d contaminated=%d (%.1f%%) known_false_groups_resurfaced=%d/%d\n",
		len(groups), contaminated, 100*float64(contaminated)/float64(max(len(groups), 1)), len(resurfaced), len(known))
}

func load(path string) map[string][]string {
	b, err := os.ReadFile(path)
	if err != nil {
		fail(err.Error())
	}
	var groups [][]string
	if err := json.Unmarshal(b, &groups); err != nil {
		fail(err.Error())
	}
	m := make(map[string][]string, len(groups))
	for _, g := range groups {
		m[strings.Join(g, "\x00")] = g
	}
	return m
}

func runDiff(aPath, bPath string) {
	a, b := load(aPath), load(bPath)
	var onlyA, onlyB, same int
	for k := range a {
		if _, ok := b[k]; ok {
			same++
		} else {
			onlyA++
		}
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			onlyB++
		}
	}
	fmt.Printf("identical groups: %d\nonly in %s: %d\nonly in %s: %d\n", same, aPath, onlyA, bPath, onlyB)
}

func fail(msg string) {
	fmt.Fprintln(os.Stderr, msg)
	os.Exit(1)
}

type edgeKey struct{ a, b int64 }

// runSweep measures, per slack value, how many pairs are accepted and how many of those the
// user has already marked as "not a match". Pairs are compared directly, so the result does
// not depend on how clusters are later turned into groups.
func runSweep(d *db.Database, records []db.FileRecord, cfg config.Settings, known []db.IgnoredGroup, list string, capN int) {
	falsePair := map[string]map[string]bool{}
	for _, ig := range known {
		for i := 0; i < len(ig.IdentifierHashes); i++ {
			for j := i + 1; j < len(ig.IdentifierHashes); j++ {
				x, y := ig.IdentifierHashes[i], ig.IdentifierHashes[j]
				if falsePair[x] == nil {
					falsePair[x] = map[string]bool{}
				}
				if falsePair[y] == nil {
					falsePair[y] = map[string]bool{}
				}
				falsePair[x][y], falsePair[y][x] = true, true
			}
		}
	}

	type run struct {
		slack float64
		edges map[edgeKey]float64
		bad   map[edgeKey]bool
	}
	var runs []run
	required := cfg.Percent / 100.0
	for _, field := range strings.Split(list, ",") {
		slack, err := strconv.ParseFloat(strings.TrimSpace(field), 64)
		if err != nil {
			fail("bad -sweep value: " + field)
		}
		r := run{slack: slack, edges: map[edgeKey]float64{}, bad: map[edgeKey]bool{}}
		e := engine.NewComparisonEngine(d)
		e.SetTuning(slack, capN)
		e.SetEdgeHook(func(a, b *db.FileRecord, score float64) {
			k := edgeKey{a.ID, b.ID}
			if k.a > k.b {
				k.a, k.b = k.b, k.a
			}
			r.edges[k] = score
			if falsePair[a.GetIdentifierHash()][b.GetIdentifierHash()] {
				r.bad[k] = true
			}
		})
		t := time.Now()
		cfgRun := cfg
		e.Compare(context.Background(), records, nil, cfgRun, nil)
		fmt.Printf("slack %.3f: %d accepted pairs, %d known-false (%.2f%%)  [%.0fs]\n", slack, len(r.edges), len(r.bad),
			100*float64(len(r.bad))/float64(max(len(r.edges), 1)), time.Since(t).Seconds())
		runs = append(runs, r)
	}

	fmt.Println("\nwhat each step adds over the previous slack:")
	for i := 1; i < len(runs); i++ {
		prev, cur := runs[i-1], runs[i]
		added, addedBad := 0, 0
		for k := range cur.edges {
			if _, ok := prev.edges[k]; !ok {
				added++
				if cur.bad[k] {
					addedBad++
				}
			}
		}
		fmt.Printf("  slack %.3f -> %.3f: +%d pairs, %d of them known-false (%.2f%%)\n", prev.slack, cur.slack, added, addedBad,
			100*float64(addedBad)/float64(max(added, 1)))
	}

	base := runs[0]
	fmt.Printf("\nknown-false rate by score band (slack %.3f run, threshold %.0f%%):\n", base.slack, required*100)
	bands := []struct {
		name   string
		lo, hi float64
	}{{">= +8 pts", required + 0.08, 2}, {"+4..+8", required + 0.04, required + 0.08}, {"+2..+4", required + 0.02, required + 0.04}, {"0..+2", required, required + 0.02}}
	for _, b := range bands {
		n, bad := 0, 0
		for k, sc := range base.edges {
			if sc >= b.lo && sc < b.hi {
				n++
				if base.bad[k] {
					bad++
				}
			}
		}
		fmt.Printf("  %-10s %7d pairs, %6d known-false (%.2f%%)\n", b.name, n, bad, 100*float64(bad)/float64(max(n, 1)))
	}
	last := runs[len(runs)-1]
	n, bad := 0, 0
	for k, sc := range last.edges {
		if sc < required {
			n++
			if last.bad[k] {
				bad++
			}
		}
	}
	fmt.Printf("  %-10s %7d pairs, %6d known-false (%.2f%%)   <- accepted below the threshold by peak frames (slack %.3f)\n", "below", n, bad, 100*float64(bad)/float64(max(n, 1)), last.slack)
}
