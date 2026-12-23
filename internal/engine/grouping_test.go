package engine

import (
	"fmt"
	"math/rand"
	"sort"
	"testing"

	"vdfusion/internal/db"
)

func groupRecords(n int) []db.FileRecord {
	recs := make([]db.FileRecord, n)
	for i := range recs {
		recs[i] = db.FileRecord{ID: int64(i + 1), Path: fmt.Sprintf("/f%03d.mp4", i), Size: int64(10_000 - i), Modified: 1}
	}
	return recs
}

func e(i, j int, score float64) matchEdge { return matchEdge{i: i, j: j, score: score} }

// together reports whether some group holds both files.
func together(groups []DuplicateGroup, recs []db.FileRecord, i, j int) bool {
	for _, g := range groups {
		a, b := false, false
		for _, f := range g.Files {
			a = a || f.Path == recs[i].Path
			b = b || f.Path == recs[j].Path
		}
		if a && b {
			return true
		}
	}
	return false
}

func TestEveryAcceptedPairIsShown(t *testing.T) {
	recs := groupRecords(5)
	// a chain 0-1-2-3 plus a separate pair 3-4: no pair may be hidden by how groups are arranged
	edges := []matchEdge{e(0, 1, 0.95), e(1, 2, 0.94), e(2, 3, 0.93), e(3, 4, 0.92)}
	groups := groupEdges(recs, edges, nil, 0)
	for _, ed := range edges {
		if !together(groups, recs, ed.i, ed.j) {
			t.Errorf("accepted pair %d-%d is not shown in any group", ed.i, ed.j)
		}
	}
}

func TestMutualCopiesAreOneGroup(t *testing.T) {
	recs := groupRecords(4)
	var edges []matchEdge
	for i := 0; i < 4; i++ {
		for j := i + 1; j < 4; j++ {
			edges = append(edges, e(i, j, 0.97))
		}
	}
	groups := groupEdges(recs, edges, nil, 0)
	if len(groups) != 1 || len(groups[0].Files) != 4 {
		t.Fatalf("four mutual copies should be one group of 4, got %d groups: %+v", len(groups), groups)
	}
}

func TestPairIsAnchoredOnTheLargerFile(t *testing.T) {
	recs := groupRecords(2) // file 0 is larger
	groups := groupEdges(recs, []matchEdge{e(1, 0, 0.9)}, nil, 0)
	if len(groups) != 1 || groups[0].Files[0].Path != recs[0].Path || groups[0].Files[0].Similarity != 100 {
		t.Fatalf("the larger file should lead the pair with similarity 100, got %+v", groups)
	}
	if got := groups[0].Files[1].Similarity; got < 89.99 || got > 90.01 {
		t.Errorf("the other file should carry its real score (90), got %v", got)
	}
}

func TestSimilarityIsTheRealScoreAgainstTheHub(t *testing.T) {
	recs := groupRecords(4)
	groups := groupEdges(recs, []matchEdge{e(0, 1, 0.99), e(0, 2, 0.91), e(0, 3, 0.95)}, nil, 0)
	if len(groups) != 1 {
		t.Fatalf("one hub with three matches should be one group, got %d", len(groups))
	}
	want := map[string]float64{recs[1].Path: 99, recs[2].Path: 91, recs[3].Path: 95}
	for _, f := range groups[0].Files[1:] {
		if d := f.Similarity - want[f.Path]; d < -1e-9 || d > 1e-9 {
			t.Errorf("%s: similarity %v, want %v", f.Path, f.Similarity, want[f.Path])
		}
	}
	for i := 2; i < len(groups[0].Files); i++ {
		if groups[0].Files[i-1].Similarity < groups[0].Files[i].Similarity {
			t.Error("members should be listed best match first")
		}
	}
}

func TestBlacklistedPairsNeverShareAGroup(t *testing.T) {
	recs := groupRecords(4)
	h := func(i int) string { return recs[i].GetIdentifierHash() }
	ignored := map[string]map[string]bool{
		h(1): {h(2): true},
		h(2): {h(1): true},
	}
	// file 0 matches 1, 2 and 3; the user said 1 and 2 are not a match with each other
	edges := []matchEdge{e(0, 1, 0.96), e(0, 2, 0.95), e(0, 3, 0.94)}
	groups := groupEdges(recs, edges, ignored, 0)
	for _, ed := range edges {
		if !together(groups, recs, ed.i, ed.j) {
			t.Errorf("accepted pair %d-%d must still be shown", ed.i, ed.j)
		}
	}
	for _, g := range groups {
		has1, has2 := false, false
		for _, f := range g.Files {
			has1 = has1 || f.Path == recs[1].Path
			has2 = has2 || f.Path == recs[2].Path
		}
		if has1 && has2 {
			t.Errorf("a group holds a blacklisted pair: %s", g.ID)
		}
	}
}

func TestHugeHubIsSplitNotTruncated(t *testing.T) {
	const spokes = 250
	recs := groupRecords(spokes + 1)
	var edges []matchEdge
	for j := 1; j <= spokes; j++ {
		edges = append(edges, e(0, j, 0.9+float64(j)/10_000))
	}
	groups := groupEdges(recs, edges, nil, 50)
	for _, g := range groups {
		if len(g.Files) > 50 {
			t.Fatalf("group of %d files exceeds the limit of 50", len(g.Files))
		}
	}
	for _, ed := range edges {
		if !together(groups, recs, ed.i, ed.j) {
			t.Fatalf("pair %d-%d was dropped when the hub was split", ed.i, ed.j)
		}
	}
	if len(groups) < spokes/49 {
		t.Errorf("expected at least %d groups for %d spokes, got %d", spokes/49, spokes, len(groups))
	}
}

// Random graphs: whatever the shape, nothing accepted may be hidden, nothing blacklisted may be
// grouped together, and the same input must always give the same output.
func TestGroupingInvariantsOnRandomGraphs(t *testing.T) {
	for seed := int64(1); seed <= 20; seed++ {
		r := rand.New(rand.NewSource(seed))
		n := 40 + r.Intn(160)
		recs := groupRecords(n)
		h := func(i int) string { return recs[i].GetIdentifierHash() }

		ignored := map[string]map[string]bool{}
		blocked := map[[2]int]bool{}
		for k := 0; k < n/4; k++ {
			a, b := r.Intn(n), r.Intn(n)
			if a == b {
				continue
			}
			if ignored[h(a)] == nil {
				ignored[h(a)] = map[string]bool{}
			}
			if ignored[h(b)] == nil {
				ignored[h(b)] = map[string]bool{}
			}
			ignored[h(a)][h(b)], ignored[h(b)][h(a)] = true, true
			blocked[[2]int{min(a, b), max(a, b)}] = true
		}
		seen := map[[2]int]bool{}
		var edges []matchEdge
		for k := 0; k < n*3; k++ {
			a, b := r.Intn(n), r.Intn(n)
			if a == b {
				continue
			}
			key := [2]int{min(a, b), max(a, b)}
			if seen[key] || blocked[key] { // the comparison never accepts a blacklisted pair
				continue
			}
			seen[key] = true
			edges = append(edges, e(a, b, 0.8+r.Float64()*0.2))
		}

		first := groupEdges(recs, edges, ignored, 25)
		second := groupEdges(recs, edges, ignored, 25)
		if len(first) != len(second) {
			t.Fatalf("seed %d: not deterministic (%d vs %d groups)", seed, len(first), len(second))
		}
		for i := range first {
			if first[i].ID != second[i].ID {
				t.Fatalf("seed %d: group %d differs between identical runs", seed, i)
			}
		}

		for _, ed := range edges {
			if !together(first, recs, ed.i, ed.j) {
				t.Fatalf("seed %d: accepted pair %d-%d is hidden", seed, ed.i, ed.j)
			}
		}
		for _, g := range first {
			if len(g.Files) < 2 || len(g.Files) > 25 {
				t.Fatalf("seed %d: group size %d outside [2,25]", seed, len(g.Files))
			}
			idx := map[string]int{}
			for i := range recs {
				idx[recs[i].Path] = i
			}
			var members []int
			for _, f := range g.Files {
				members = append(members, idx[f.Path])
			}
			sort.Ints(members)
			for a := 0; a < len(members); a++ {
				for b := a + 1; b < len(members); b++ {
					if blocked[[2]int{members[a], members[b]}] {
						t.Fatalf("seed %d: group holds blacklisted pair %d-%d", seed, members[a], members[b])
					}
				}
			}
		}
	}
}
