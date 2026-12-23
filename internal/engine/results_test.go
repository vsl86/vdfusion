package engine

import "testing"

func grp(id string, paths ...string) DuplicateGroup {
	files := make([]FileInfo, len(paths))
	for i, p := range paths {
		files[i] = FileInfo{Path: p, Size: int64(1000 - i)}
	}
	return DuplicateGroup{ID: id, Files: files}
}

// Groups may overlap, so a file shown in several groups must still count once.
func TestTotalFilesCountsEachFileOnce(t *testing.T) {
	rm := NewResultsManager()
	rm.SetResults([]DuplicateGroup{grp("g1", "/a", "/b"), grp("g2", "/b", "/c"), grp("g3", "/c", "/d", "/a")})
	if got := rm.GetResultsWrapped(0, 0); got.TotalFiles != 4 || got.Total != 3 {
		t.Fatalf("want 4 distinct files in 3 groups, got %d files in %d groups", got.TotalFiles, got.Total)
	}
}

func TestRemoveFilesRemovesItFromEveryGroupAndRecounts(t *testing.T) {
	rm := NewResultsManager()
	rm.SetResults([]DuplicateGroup{grp("g1", "/a", "/b"), grp("g2", "/b", "/c"), grp("g3", "/c", "/d", "/a")})
	rm.RemoveFiles([]string{"/b"})
	got := rm.GetResultsWrapped(0, 0)
	// g1 and g2 drop below two files and disappear; g3 is untouched
	if got.Total != 1 || got.TotalFiles != 3 {
		t.Fatalf("want 1 group of 3 distinct files, got %d groups, %d files", got.Total, got.TotalFiles)
	}
	for _, g := range got.Items {
		for _, f := range g.Files {
			if f.Path == "/b" {
				t.Error("a deleted file is still listed")
			}
		}
	}
}

func TestExcludeFilesOnlyTouchesGroupsHoldingTwoOfThem(t *testing.T) {
	rm := NewResultsManager()
	rm.SetResults([]DuplicateGroup{
		grp("g1", "/a", "/b", "/x"), // holds both excluded files
		grp("g2", "/a", "/c"),       // holds only /a: that match is still valid
		grp("g3", "/b", "/d"),       // holds only /b
	})
	rm.ExcludeFiles([]string{"/a", "/b"})
	got := rm.GetResultsWrapped(0, 0)
	ids := map[string]int{}
	for _, g := range got.Items {
		ids[g.ID] = len(g.Files)
	}
	if _, ok := ids["g1"]; ok {
		t.Errorf("g1 is left with only /x after the exclusion and must disappear, got %v", ids)
	}
	if ids["g2"] != 2 || ids["g3"] != 2 {
		t.Errorf("groups holding just one excluded file must keep it, got %v", ids)
	}
	if got.TotalFiles != 4 { // /a /c /b /d
		t.Errorf("distinct files after exclusion: want 4, got %d", got.TotalFiles)
	}
}

func TestExcludeFilesKeepsTheRestOfALargerGroup(t *testing.T) {
	rm := NewResultsManager()
	rm.SetResults([]DuplicateGroup{grp("g1", "/h", "/a", "/b", "/c")})
	rm.ExcludeFiles([]string{"/a", "/b"})
	got := rm.GetResultsWrapped(0, 0)
	if got.Total != 1 || len(got.Items[0].Files) != 2 || got.TotalFiles != 2 {
		t.Fatalf("expected the group to shrink to /h and /c, got %+v", got)
	}
}
