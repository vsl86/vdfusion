package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vdfusion/internal/db"
	"vdfusion/internal/engine"
)

func newDeleteTestServer(t *testing.T) *Server {
	t.Helper()
	database, err := db.New(filepath.Join(t.TempDir(), "vdf.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	return &Server{db: database, hub: NewHub(), resultsManager: engine.NewResultsManager()}
}

func postDelete(s *Server, paths ...string) *httptest.ResponseRecorder {
	quoted := make([]string, len(paths))
	for i, p := range paths {
		quoted[i] = `"` + p + `"`
	}
	r := httptest.NewRequest("POST", "/api/files/delete", strings.NewReader(`{"paths":[`+strings.Join(quoted, ",")+`]}`))
	w := httptest.NewRecorder()
	s.handleDeleteFiles(w, r)
	return w
}

func TestDeleteReportsFailuresAndKeepsThoseFiles(t *testing.T) {
	s := newDeleteTestServer(t)
	dir := t.TempDir()

	good := filepath.Join(dir, "good.mp4")
	other := filepath.Join(dir, "other.mp4")
	// A non-empty directory cannot be removed with os.Remove, standing in for a permission failure.
	stuck := filepath.Join(dir, "stuck")
	if err := os.MkdirAll(filepath.Join(stuck, "child"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{good, other} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{good, other, stuck} {
		if err := s.db.UpsertFile(p, 1, 2, 10, 0, 0, []uint64{1}, "h264", 0, 0, nil); err != nil {
			t.Fatal(err)
		}
	}
	s.resultsManager.SetResults([]engine.DuplicateGroup{{ID: "g", Files: []engine.FileInfo{{Path: good}, {Path: other}, {Path: stuck}}}})

	w := postDelete(s, good, stuck)

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("want 500 when a delete fails, got %d (%s)", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "failed to delete 1 of 2") {
		t.Errorf("error should say what failed: %s", w.Body.String())
	}
	if _, err := os.Stat(good); !os.IsNotExist(err) {
		t.Error("good file should have been deleted from disk")
	}
	if rec, _ := s.db.GetFileByPath(good); rec != nil {
		t.Error("deleted file should be gone from the DB")
	}
	if rec, _ := s.db.GetFileByPath(stuck); rec == nil {
		t.Error("file that failed to delete must stay in the DB")
	}
	groups, _ := s.resultsManager.GetAll()
	if len(groups) != 1 || len(groups[0].Files) != 2 {
		t.Fatalf("group should keep the surviving files, got %+v", groups)
	}
	kept := map[string]bool{groups[0].Files[0].Path: true, groups[0].Files[1].Path: true}
	if !kept[other] || !kept[stuck] || kept[good] {
		t.Errorf("results should keep other+stuck and drop good: %+v", kept)
	}
}

func TestDeleteSucceedsAndTreatsMissingFilesAsGone(t *testing.T) {
	s := newDeleteTestServer(t)
	dir := t.TempDir()
	present := filepath.Join(dir, "a.mp4")
	missing := filepath.Join(dir, "already-gone.mp4")
	if err := os.WriteFile(present, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	w := postDelete(s, present, missing)

	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"deleted":2`) {
		t.Fatalf("want 200 with deleted=2, got %d (%s)", w.Code, w.Body.String())
	}
}
