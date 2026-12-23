package engine

import (
	"sort"
	"strings"

	"vdfusion/internal/db"
)

// defaultMaxGroupSize bounds how many files one displayed group may hold. A file matched to more
// files than that is shown in several groups instead of being truncated.
const defaultMaxGroupSize = 100

type neighbor struct {
	to    int
	score float64
}

type edgeKey struct{ a, b int32 }

func keyOf(i, j int) edgeKey {
	if i > j {
		i, j = j, i
	}
	return edgeKey{int32(i), int32(j)}
}

// groupEdges turns the pairs the comparison accepted into the groups shown to the user.
//
// Guarantee: every accepted pair appears together in at least one group, so no match is hidden
// by the way results are arranged. Groups may overlap (a file matching two otherwise unrelated
// files appears in both), and a group never holds a pair listed in ignored. A group is a "hub"
// file plus the files it matched; edges between those files are covered too, so a set of mutual
// copies is one group. Each file's similarity is its real score against the hub.
func groupEdges(records []db.FileRecord, edges []matchEdge, ignored map[string]map[string]bool, maxGroupSize int) []DuplicateGroup {
	if maxGroupSize < 2 {
		maxGroupSize = defaultMaxGroupSize
	}

	adj := make(map[int][]neighbor)
	for _, e := range edges {
		adj[e.i] = append(adj[e.i], neighbor{e.j, e.score})
		adj[e.j] = append(adj[e.j], neighbor{e.i, e.score})
	}

	// Larger files first, then path: the order is total, so results are reproducible.
	before := func(a, b int) bool {
		if records[a].Size != records[b].Size {
			return records[a].Size > records[b].Size
		}
		return records[a].Path < records[b].Path
	}

	// Files with the most matches become hubs first, so mutual copies collapse into one group.
	hubs := make([]int, 0, len(adj))
	for h := range adj {
		hubs = append(hubs, h)
	}
	sort.Slice(hubs, func(x, y int) bool {
		dx, dy := len(adj[hubs[x]]), len(adj[hubs[y]])
		if dx != dy {
			return dx > dy
		}
		return before(hubs[x], hubs[y])
	})

	conflicts := func(v int, members []int) bool {
		if len(ignored) == 0 {
			return false
		}
		blocked := ignored[records[v].GetIdentifierHash()]
		if blocked == nil {
			return false
		}
		for _, m := range members {
			if blocked[records[m].GetIdentifierHash()] {
				return true
			}
		}
		return false
	}

	covered := make(map[edgeKey]struct{}, len(edges))
	seen := make(map[string]bool)
	var groups []DuplicateGroup

	for _, hub := range hubs {
		for {
			var open []neighbor
			for _, nb := range adj[hub] {
				if _, done := covered[keyOf(hub, nb.to)]; !done {
					open = append(open, nb)
				}
			}
			if len(open) == 0 {
				break
			}
			sort.Slice(open, func(x, y int) bool {
				if open[x].score != open[y].score {
					return open[x].score > open[y].score
				}
				return before(open[x].to, open[y].to)
			})

			members := []int{hub}
			scoreOf := map[int]float64{hub: 1.0}
			for _, nb := range open {
				if len(members) >= maxGroupSize {
					break
				}
				if conflicts(nb.to, members) {
					continue // stays uncovered: a later round or another hub shows it without the conflict
				}
				members = append(members, nb.to)
				scoreOf[nb.to] = nb.score
			}
			if len(members) == 1 {
				// Every open neighbour is blacklisted against the hub itself, which a consistent
				// edge list never produces; drop them rather than loop forever.
				for _, nb := range open {
					covered[keyOf(hub, nb.to)] = struct{}{}
				}
				continue
			}

			inGroup := make(map[int]struct{}, len(members))
			for _, m := range members {
				inGroup[m] = struct{}{}
			}
			for _, m := range members {
				for _, nb := range adj[m] {
					if _, ok := inGroup[nb.to]; ok {
						covered[keyOf(m, nb.to)] = struct{}{}
					}
				}
			}

			files := make([]FileInfo, len(members))
			paths := make([]string, len(members))
			for i, m := range members {
				r := &records[m]
				files[i] = FileInfo{
					Path: r.Path, Size: r.Size, Duration: r.Duration, Width: r.Width, Height: r.Height,
					IdentifierHash: r.GetIdentifierHash(), Codec: r.Codec, Bitrate: r.Bitrate, FPS: r.FPS,
					Similarity: scoreOf[m] * 100.0,
				}
				paths[i] = r.Path
			}
			sort.Strings(paths)
			id := strings.Join(paths, "|") + "|"
			if seen[id] {
				continue
			}
			seen[id] = true
			groups = append(groups, DuplicateGroup{ID: id, Files: files})
		}
	}

	sort.Slice(groups, func(i, j int) bool {
		si, sj := getGroupSimilarity(groups[i]), getGroupSimilarity(groups[j])
		if si != sj {
			return si > sj
		}
		return groups[i].ID < groups[j].ID
	})
	return groups
}
