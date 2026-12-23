package db

import (
	"database/sql"
	"math"
	"path/filepath"
	"testing"
	"time"

	"vdfusion/internal/neural"

	"github.com/viant/sqlite-vec/vector"
)

func floatEq(a, b float32) bool {
	return math.Abs(float64(a-b)) < 1e-5
}

func vectorsEqual(t *testing.T, got, want [][]float32) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("len(got)=%d len(want)=%d", len(got), len(want))
	}
	for i := range want {
		if len(got[i]) != len(want[i]) {
			t.Fatalf("vec[%d] len(got)=%d len(want)=%d", i, len(got[i]), len(want[i]))
		}
		for j := range want[i] {
			if !floatEq(got[i][j], want[i][j]) {
				t.Fatalf("vec[%d][%d]=%v want %v", i, j, got[i][j], want[i][j])
			}
		}
	}
}

func openTestDB(t *testing.T) *Database {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")
	d, err := New(path)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func TestNewRegistersVecAndShadow(t *testing.T) {
	d := openTestDB(t)

	// Virtual table must exist.
	var name string
	err := d.conn.QueryRow(
		`SELECT name FROM sqlite_master WHERE type='table' AND name='file_embeddings'`,
	).Scan(&name)
	if err != nil {
		t.Fatalf("file_embeddings vtab missing: %v", err)
	}

	// Shadow table must exist.
	err = d.conn.QueryRow(
		`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, embeddingsShadowTable,
	).Scan(&name)
	if err != nil {
		t.Fatalf("shadow table missing: %v", err)
	}

	// vector_storage must exist.
	err = d.conn.QueryRow(
		`SELECT name FROM sqlite_master WHERE type='table' AND name='vector_storage'`,
	).Scan(&name)
	if err != nil {
		t.Fatalf("vector_storage missing: %v", err)
	}
}

func TestStoreAndLoadNeuralEmbeddings(t *testing.T) {
	d := openTestDB(t)

	vecs := [][]float32{
		{1, 0, 0, 0},
		{0, 1, 0, 0},
		{0.5, 0.5, 0, 0},
	}
	packed := neural.PackEmbeddings(vecs)

	err := d.UpsertFileWithNeural(
		"/videos/a.mp4", 100, 1000, 10.0, 1920, 1080,
		[]uint64{1, 2, 3}, "h264", 1_000_000, 30.0, nil, packed,
	)
	if err != nil {
		t.Fatalf("UpsertFileWithNeural: %v", err)
	}

	// GetFileByPath loads embeddings on demand.
	rec, err := d.GetFileByPath("/videos/a.mp4")
	if err != nil {
		t.Fatalf("GetFileByPath: %v", err)
	}
	if rec == nil {
		t.Fatal("expected record")
	}
	vectorsEqual(t, rec.NeuralEmbeddings, vecs)

	// GetNeuralEmbeddingsByPath works independently.
	got, err := d.GetNeuralEmbeddingsByPath("/videos/a.mp4")
	if err != nil {
		t.Fatalf("GetNeuralEmbeddingsByPath: %v", err)
	}
	vectorsEqual(t, got, vecs)

	// HasNeuralEmbeddingsByID
	ok, err := d.HasNeuralEmbeddingsByID(rec.ID)
	if err != nil {
		t.Fatalf("HasNeuralEmbeddingsByID: %v", err)
	}
	if !ok {
		t.Fatal("expected embeddings to exist")
	}

	// Embeddings must live in shadow table, not files.neural_v1.
	var neuralBlob []byte
	err = d.conn.QueryRow("SELECT neural_v1 FROM files WHERE id = ?", rec.ID).Scan(&neuralBlob)
	if err != nil {
		t.Fatalf("select neural_v1: %v", err)
	}
	if len(neuralBlob) > 0 {
		t.Fatalf("neural_v1 should be empty after sqlite-vec store, got %d bytes", len(neuralBlob))
	}

	var frameCount int
	err = d.conn.QueryRow(
		"SELECT COUNT(*) FROM "+embeddingsShadowTable+" WHERE dataset_id = ?",
		d.datasetID(rec.ID),
	).Scan(&frameCount)
	if err != nil {
		t.Fatalf("count shadow rows: %v", err)
	}
	if frameCount != len(vecs) {
		t.Fatalf("shadow frame count=%d want %d", frameCount, len(vecs))
	}
}

func TestGetAllFilesDoesNotLoadEmbeddings(t *testing.T) {
	d := openTestDB(t)

	vecs := [][]float32{{1, 0}, {0, 1}}
	packed := neural.PackEmbeddings(vecs)
	if err := d.UpsertFileWithNeural("/v/a.mp4", 1, 1, 1, 1, 1, nil, "h264", 0, 0, nil, packed); err != nil {
		t.Fatalf("upsert: %v", err)
	}

	all, err := d.GetAllFiles()
	if err != nil {
		t.Fatalf("GetAllFiles: %v", err)
	}
	if len(all) != 1 {
		t.Fatalf("len=%d", len(all))
	}
	if len(all[0].NeuralEmbeddings) != 0 {
		t.Fatalf("GetAllFiles should not attach embeddings, got %d frames", len(all[0].NeuralEmbeddings))
	}
}

func TestGetFilesByPrefixesAttachesEmbeddings(t *testing.T) {
	d := openTestDB(t)

	v1 := [][]float32{{1, 0, 0}}
	v2 := [][]float32{{0, 1, 0}}
	if err := d.UpsertFileWithNeural("/media/a.mp4", 1, 1, 1, 1, 1, nil, "h264", 0, 0, nil, neural.PackEmbeddings(v1)); err != nil {
		t.Fatal(err)
	}
	if err := d.UpsertFileWithNeural("/media/b.mp4", 2, 2, 1, 1, 1, nil, "h264", 0, 0, nil, neural.PackEmbeddings(v2)); err != nil {
		t.Fatal(err)
	}
	// Outside prefix
	if err := d.UpsertFileWithNeural("/other/c.mp4", 3, 3, 1, 1, 1, nil, "h264", 0, 0, nil, neural.PackEmbeddings(v1)); err != nil {
		t.Fatal(err)
	}

	recs, err := d.GetFilesByPrefixes([]string{"/media"})
	if err != nil {
		t.Fatalf("GetFilesByPrefixes: %v", err)
	}
	if len(recs) != 2 {
		t.Fatalf("len=%d want 2", len(recs))
	}
	for _, r := range recs {
		if len(r.NeuralEmbeddings) == 0 {
			t.Fatalf("expected embeddings for %s", r.Path)
		}
	}
}

func TestUpdateNeuralEmbeddings(t *testing.T) {
	d := openTestDB(t)

	if err := d.UpsertFile("/x.mp4", 1, 1, 1, 1, 1, nil, "h264", 0, 0, nil); err != nil {
		t.Fatal(err)
	}
	rec, err := d.GetFileByPath("/x.mp4")
	if err != nil || rec == nil {
		t.Fatalf("GetFileByPath: %v rec=%v", err, rec)
	}
	if len(rec.NeuralEmbeddings) != 0 {
		t.Fatal("expected no embeddings yet")
	}

	vecs := [][]float32{{0.1, 0.2, 0.3}}
	if err := d.UpdateNeuralEmbeddings("/x.mp4", neural.PackEmbeddings(vecs)); err != nil {
		t.Fatalf("UpdateNeuralEmbeddings: %v", err)
	}
	rec, err = d.GetFileByPath("/x.mp4")
	if err != nil {
		t.Fatal(err)
	}
	vectorsEqual(t, rec.NeuralEmbeddings, vecs)
}

func TestDeleteFileRemovesEmbeddings(t *testing.T) {
	d := openTestDB(t)

	vecs := [][]float32{{1, 0}}
	if err := d.UpsertFileWithNeural("/del.mp4", 1, 1, 1, 1, 1, nil, "h264", 0, 0, nil, neural.PackEmbeddings(vecs)); err != nil {
		t.Fatal(err)
	}
	rec, _ := d.GetFileByPath("/del.mp4")
	if rec == nil {
		t.Fatal("missing record")
	}
	id := rec.ID

	if err := d.DeleteFile("/del.mp4"); err != nil {
		t.Fatalf("DeleteFile: %v", err)
	}

	var count int
	_ = d.conn.QueryRow(
		"SELECT COUNT(*) FROM "+embeddingsShadowTable+" WHERE dataset_id = ?",
		datasetIDForFile(id),
	).Scan(&count)
	if count != 0 {
		t.Fatalf("orphan embeddings remain: %d", count)
	}
}

func TestMigrateLegacyNeuralV1(t *testing.T) {
	// Build a DB with legacy neural_v1 blobs by writing them directly, then
	// re-open via New() so migrateLegacyEmbeddings runs.
	dir := t.TempDir()
	path := filepath.Join(dir, "legacy.db")

	d1, err := New(path)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	vecs := [][]float32{
		{1, 0, 0, 0},
		{0, 0, 1, 0},
	}
	packed := neural.PackEmbeddings(vecs)

	// Insert a file row with neural_v1 set the old way (bypass store helpers).
	_, err = d1.conn.Exec(`
		INSERT INTO files (path, size, modified, duration, width, height, phashes, codec, bitrate, fps, warnings, identifier_hash, neural_v1)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		"/legacy.mp4", 10, 20, 1.0, 64, 64, nil, "h264", 0, 0.0, "", "ABC", packed,
	)
	if err != nil {
		t.Fatalf("insert legacy: %v", err)
	}
	// Clear any shadow rows that shouldn't exist yet for this path.
	_, _ = d1.conn.Exec("DELETE FROM " + embeddingsShadowTable)
	_ = d1.Close()

	// Re-open triggers migrateLegacyEmbeddings.
	d2, err := New(path)
	if err != nil {
		t.Fatalf("reopen New: %v", err)
	}
	defer d2.Close()

	rec, err := d2.GetFileByPath("/legacy.mp4")
	if err != nil {
		t.Fatalf("GetFileByPath: %v", err)
	}
	if rec == nil {
		t.Fatal("missing record after migration")
	}
	vectorsEqual(t, rec.NeuralEmbeddings, vecs)

	// Legacy column cleared.
	var blob []byte
	if err := d2.conn.QueryRow("SELECT neural_v1 FROM files WHERE path = ?", "/legacy.mp4").Scan(&blob); err != nil {
		t.Fatal(err)
	}
	if len(blob) > 0 {
		t.Fatalf("neural_v1 not cleared after migration, len=%d", len(blob))
	}
}

func TestReplaceEmbeddingsOnUpdate(t *testing.T) {
	d := openTestDB(t)

	old := [][]float32{{1, 0}, {0, 1}}
	if err := d.UpsertFileWithNeural("/r.mp4", 1, 1, 1, 1, 1, nil, "h264", 0, 0, nil, neural.PackEmbeddings(old)); err != nil {
		t.Fatal(err)
	}

	// Replace with a single different vector.
	newer := [][]float32{{0, 0, 1}}
	if err := d.UpdateNeuralEmbeddings("/r.mp4", neural.PackEmbeddings(newer)); err != nil {
		t.Fatal(err)
	}

	got, err := d.GetNeuralEmbeddingsByPath("/r.mp4")
	if err != nil {
		t.Fatal(err)
	}
	vectorsEqual(t, got, newer)
}

func TestEncodeDecodeRoundTripMatchesVectorPkg(t *testing.T) {
	// Sanity: storage uses vector.EncodeEmbedding, which must round-trip.
	src := []float32{0.1, -0.2, 0.3, 0.4}
	blob, err := vector.EncodeEmbedding(src)
	if err != nil {
		t.Fatal(err)
	}
	got, err := vector.DecodeEmbedding(blob)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(src) {
		t.Fatalf("len")
	}
	for i := range src {
		if !floatEq(got[i], src[i]) {
			t.Fatalf("mismatch at %d", i)
		}
	}
}

func TestResetClearsEmbeddings(t *testing.T) {
	d := openTestDB(t)
	if err := d.UpsertFileWithNeural("/z.mp4", 1, 1, 1, 1, 1, nil, "h264", 0, 0, nil, neural.PackEmbeddings([][]float32{{1}})); err != nil {
		t.Fatal(err)
	}
	if err := d.Reset(); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = d.conn.QueryRow("SELECT COUNT(*) FROM " + embeddingsShadowTable).Scan(&n)
	if n != 0 {
		t.Fatalf("shadow rows remain after Reset: %d", n)
	}
	_ = d.conn.QueryRow("SELECT COUNT(*) FROM files").Scan(&n)
	if n != 0 {
		t.Fatalf("files remain after Reset: %d", n)
	}
}

func TestNeuralModelTrackingAndClear(t *testing.T) {
	d := openTestDB(t)

	// Default model for legacy/new DBs is clip-vit-b32
	if got := d.GetNeuralModel(); got != neural.DefaultModelID {
		t.Fatalf("expected default model %q, got %q", neural.DefaultModelID, got)
	}

	if err := d.UpsertFileWithNeural("/keep.mp4", 100, 1, 10, 1920, 1080, []uint64{0x1234}, "h264", 0, 0, nil, neural.PackEmbeddings([][]float32{{1, 2, 3}})); err != nil {
		t.Fatal(err)
	}

	cnt, err := d.GetNeuralEmbeddingCount()
	if err != nil || cnt != 1 {
		t.Fatalf("expected embedding count 1, got %d (err=%v)", cnt, err)
	}

	if err := d.ClearNeuralEmbeddings(); err != nil {
		t.Fatal(err)
	}
	if err := d.SetNeuralModel(neural.ModelDINOv2Small); err != nil {
		t.Fatal(err)
	}

	if got := d.GetNeuralModel(); got != neural.ModelDINOv2Small {
		t.Fatalf("expected model %q, got %q", neural.ModelDINOv2Small, got)
	}
	cnt, err = d.GetNeuralEmbeddingCount()
	if err != nil || cnt != 0 {
		t.Fatalf("expected embedding count 0 after clear, got %d (err=%v)", cnt, err)
	}

	// File record & pHash must be preserved!
	all, err := d.GetAllFiles()
	if err != nil || len(all) != 1 || len(all[0].PHashV2s) != 1 || all[0].PHashV2s[0] != 0x1234 {
		t.Fatalf("expected file and pHash preserved after ClearNeuralEmbeddings, got %+v (err=%v)", all, err)
	}
}

func TestSideBySideMultiModelEmbeddings(t *testing.T) {
	d := openTestDB(t)

	clipVec := make([]float32, 512)
	clipVec[0] = 0.9
	dinoVec := make([]float32, 384)
	dinoVec[0] = 0.7

	// Store an embedding under the retired model's legacy (unprefixed) namespace
	if err := d.SetNeuralModel(neural.LegacyModelID); err != nil {
		t.Fatal(err)
	}
	if err := d.UpsertFileWithNeural("/dual.mp4", 100, 1, 10, 1920, 1080, []uint64{0xABCD}, "h264", 0, 0, nil, neural.PackEmbeddings([][]float32{clipVec})); err != nil {
		t.Fatal(err)
	}

	// Switch active model to DINOv2 and store DINOv2 embedding for the same file
	if err := d.SetNeuralModel(neural.ModelDINOv2Small); err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateNeuralEmbeddings("/dual.mp4", neural.PackEmbeddings([][]float32{dinoVec})); err != nil {
		t.Fatal(err)
	}

	counts, err := d.GetNeuralEmbeddingCountsByModel()
	if err != nil {
		t.Fatal(err)
	}
	// Only selectable models are reported; the retired model's data stays stored but unlisted.
	if _, listed := counts[neural.LegacyModelID]; listed || counts[neural.ModelDINOv2Small] != 1 {
		t.Fatalf("expected only the DINOv2 count (1), got %+v", counts)
	}

	// Reading under DINOv2 returns 384-d
	gotDino, err := d.GetNeuralEmbeddingsByPath("/dual.mp4")
	if err != nil || len(gotDino) != 1 || len(gotDino[0]) != 384 {
		t.Fatalf("expected 384-d DINOv2 embedding, got len=%d (err=%v)", len(gotDino), err)
	}

	// Switching back to CLIP returns 512-d without re-scanning
	if err := d.SetNeuralModel(neural.LegacyModelID); err != nil {
		t.Fatal(err)
	}
	gotClip, err := d.GetNeuralEmbeddingsByPath("/dual.mp4")
	if err != nil || len(gotClip) != 1 || len(gotClip[0]) != 512 {
		t.Fatalf("expected 512-d CLIP embedding, got len=%d (err=%v)", len(gotClip), err)
	}
}

func TestGetStatsMaxThumbnails(t *testing.T) {
	d := openTestDB(t)

	// Initially empty
	stats, err := d.GetStats()
	if err != nil {
		t.Fatalf("GetStats: %v", err)
	}
	if maxT, ok := stats["max_thumbnails"].(int); !ok || maxT != 0 {
		t.Fatalf("expected max_thumbnails = 0 on empty db, got %v", stats["max_thumbnails"])
	}

	// Insert file with 4 hashes
	hashes4 := make([]uint64, 4)
	if err := d.UpsertFile("/a.mp4", 100, 1, 10.0, 1920, 1080, hashes4, "h264", 1000, 30.0, nil); err != nil {
		t.Fatalf("UpsertFile: %v", err)
	}

	stats, err = d.GetStats()
	if err != nil {
		t.Fatalf("GetStats: %v", err)
	}
	if maxT, ok := stats["max_thumbnails"].(int); !ok || maxT != 4 {
		t.Fatalf("expected max_thumbnails = 4, got %v", stats["max_thumbnails"])
	}

	// Insert another file with 21 hashes
	hashes21 := make([]uint64, 21)
	if err := d.UpsertFile("/b.mp4", 200, 1, 10.0, 1920, 1080, hashes21, "h264", 1000, 30.0, nil); err != nil {
		t.Fatalf("UpsertFile: %v", err)
	}

	stats, err = d.GetStats()
	if err != nil {
		t.Fatalf("GetStats: %v", err)
	}
	if maxT, ok := stats["max_thumbnails"].(int); !ok || maxT != 21 {
		t.Fatalf("expected max_thumbnails = 21, got %v", stats["max_thumbnails"])
	}
}

func TestLegacyIdentifierHashBackfillDoesNotDeadlock(t *testing.T) {
	p := filepath.Join(t.TempDir(), "legacy.db")
	raw, err := sql.Open("sqlite", p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`CREATE TABLE files(id INTEGER PRIMARY KEY AUTOINCREMENT, path TEXT UNIQUE, size INTEGER, modified INTEGER, duration REAL, phashes BLOB, codec TEXT, bitrate INTEGER, fps REAL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO files(path,size,modified,duration,codec,bitrate,fps) VALUES('/a.mp4',1,2,3,'h264',0,0),('/b.mp4',4,5,6,'h264',0,0)`); err != nil {
		t.Fatal(err)
	}
	raw.Close()

	type result struct {
		d   *Database
		err error
	}
	done := make(chan result, 1)
	go func() {
		d, err := New(p)
		done <- result{d, err}
	}()
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatal(r.err)
		}
		defer r.d.Close()
		recs, err := r.d.GetAllFiles()
		if err != nil {
			t.Fatal(err)
		}
		for _, rec := range recs {
			if rec.IdentifierHash == "" {
				t.Errorf("%s: identifier_hash not backfilled", rec.Path)
			}
		}
	case <-time.After(10 * time.Second):
		t.Fatal("New() deadlocked on legacy identifier_hash backfill")
	}
}

func TestUpsertRefreshesIdentifierHash(t *testing.T) {
	d := openTestDB(t)
	if err := d.UpsertFile("/v/a.mp4", 1, 2, 10, 0, 0, []uint64{1}, "h264", 0, 0, nil); err != nil {
		t.Fatal(err)
	}
	if err := d.UpsertFile("/v/a.mp4", 5, 6, 10, 0, 0, []uint64{1}, "h264", 0, 0, nil); err != nil {
		t.Fatal(err)
	}
	r, err := d.GetFileByPath("/v/a.mp4")
	if err != nil || r == nil {
		t.Fatalf("GetFileByPath: %v", err)
	}
	if r.IdentifierHash != r.GetIdentifierHash() {
		t.Errorf("stored identifier_hash %q is stale; expected %q", r.IdentifierHash, r.GetIdentifierHash())
	}
}

func TestPrefixMatchIsLiteral(t *testing.T) {
	d := openTestDB(t)
	for _, p := range []string{"/media/my_videos/a.mp4", "/media/myXvideos/b.mp4", "/Media/my_videos/c.mp4", "/media/my_videos_old/d.mp4"} {
		if err := d.UpsertFile(p, 1, 2, 10, 0, 0, []uint64{1}, "h264", 0, 0, nil); err != nil {
			t.Fatal(err)
		}
	}
	recs, err := d.GetFilesByPrefixesMetadata([]string{"/media/my_videos"})
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 || recs[0].Path != "/media/my_videos/a.mp4" {
		t.Errorf("expected only /media/my_videos/a.mp4, got %+v", recs)
	}
}

func TestExportToIncludesRecentWrites(t *testing.T) {
	d := openTestDB(t)
	if err := d.UpsertFile("/v/a.mp4", 1, 2, 10, 0, 0, []uint64{1}, "h264", 0, 0, nil); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "backup.db")
	if err := d.ExportTo(dest); err != nil {
		t.Fatal(err)
	}
	// Exporting over an existing file must also work.
	if err := d.ExportTo(dest); err != nil {
		t.Fatalf("overwrite export: %v", err)
	}
	b, err := New(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	recs, err := b.GetAllFiles()
	if err != nil || len(recs) != 1 {
		t.Fatalf("expected 1 record in export, got %d (err=%v)", len(recs), err)
	}
}

func storeBothModels(t *testing.T, d *Database, path string) int64 {
	t.Helper()
	if err := d.UpsertFile(path, 1, 2, 10, 0, 0, []uint64{1}, "h264", 0, 0, nil); err != nil {
		t.Fatal(err)
	}
	rec, err := d.GetFileByPath(path)
	if err != nil || rec == nil {
		t.Fatalf("GetFileByPath: %v", err)
	}
	unit := func(dim int) [][]float32 {
		v := make([]float32, dim)
		v[0] = 1
		return [][]float32{v, v}
	}
	if err := d.SetNeuralModel(neural.LegacyModelID); err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateNeuralEmbeddings(path, neural.PackEmbeddings(unit(512))); err != nil {
		t.Fatal(err)
	}
	if err := d.SetNeuralModel(neural.ModelDINOv2Small); err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateNeuralEmbeddings(path, neural.PackEmbeddings(unit(384))); err != nil {
		t.Fatal(err)
	}
	return rec.ID
}

func TestGetCentroidsIsolatesModels(t *testing.T) {
	d := openTestDB(t)
	id := storeBothModels(t, d, "/v/a.mp4")

	dino, err := d.GetCentroids(neural.ModelDINOv2Small)
	if err != nil {
		t.Fatal(err)
	}
	if v := dino[id]; len(dino) != 1 || len(v) != 384 {
		t.Fatalf("dinov2 centroids: want 1 entry of dim 384 for file %d, got %d entries (dim %d)", id, len(dino), len(v))
	}
	clip, err := d.GetCentroids(neural.LegacyModelID)
	if err != nil {
		t.Fatal(err)
	}
	if v := clip[id]; len(clip) != 1 || len(v) != 512 {
		t.Fatalf("clip centroids: want 1 entry of dim 512 for file %d, got %d entries (dim %d)", id, len(clip), len(v))
	}
	if empty, _ := d.GetCentroids(""); len(empty) != 1 || len(empty[id]) != 384 {
		t.Errorf("empty model id must mean the default (DINOv2) model")
	}
}

func TestDeleteFilesAndResetRemoveCentroids(t *testing.T) {
	d := openTestDB(t)
	storeBothModels(t, d, "/v/a.mp4")
	storeBothModels(t, d, "/v/b.mp4")

	if n, err := d.DeleteFiles([]string{"/v/a.mp4"}); err != nil || n != 1 {
		t.Fatalf("DeleteFiles: n=%d err=%v", n, err)
	}
	for _, m := range []string{neural.LegacyModelID, neural.ModelDINOv2Small} {
		if c, _ := d.GetCentroids(m); len(c) != 1 {
			t.Errorf("%s: want 1 centroid left after deleting one file, got %d", m, len(c))
		}
	}
	if err := d.Reset(); err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{neural.LegacyModelID, neural.ModelDINOv2Small} {
		if c, _ := d.GetCentroids(m); len(c) != 0 {
			t.Errorf("%s: Reset must clear centroids, got %d", m, len(c))
		}
	}
}

func TestHasValidNeuralEmbeddingsByIDDetectsWrongSize(t *testing.T) {
	d := openTestDB(t)
	if err := d.SetNeuralModel(neural.ModelDINOv2Small); err != nil {
		t.Fatal(err)
	}
	frames := func(dim int) []byte {
		v := make([]float32, dim)
		v[0] = 1
		return neural.PackEmbeddings([][]float32{v, v})
	}
	ids := map[string]int64{}
	for name, dim := range map[string]int{"/v/good.mp4": 384, "/v/clipsized.mp4": 512} {
		if err := d.UpsertFile(name, int64(len(name)), 1, 10, 0, 0, []uint64{1}, "h264", 0, 0, nil); err != nil {
			t.Fatal(err)
		}
		if err := d.UpdateNeuralEmbeddings(name, frames(dim)); err != nil {
			t.Fatal(err)
		}
		rec, _ := d.GetFileByPath(name)
		ids[name] = rec.ID
	}

	for _, tc := range []struct {
		name string
		id   int64
		dim  int
		want bool
	}{
		{"correct size", ids["/v/good.mp4"], 384, true},
		{"CLIP-sized vectors under the DINOv2 name", ids["/v/clipsized.mp4"], 384, false},
		{"existence only (dim 0)", ids["/v/clipsized.mp4"], 0, true},
		{"no embeddings at all", 999999, 384, false},
	} {
		got, err := d.HasValidNeuralEmbeddingsByID(tc.id, tc.dim)
		if err != nil || got != tc.want {
			t.Errorf("%s: got %v (err %v), want %v", tc.name, got, err, tc.want)
		}
	}
}

func TestSampleNeuralMean(t *testing.T) {
	d := openTestDB(t)
	if err := d.SetNeuralModel(neural.ModelDINOv2Small); err != nil {
		t.Fatal(err)
	}
	basis := func(dim, axis int) []float32 {
		v := make([]float32, dim)
		v[axis] = 1
		return v
	}
	add := func(path string, dim int, axes ...int) {
		if err := d.UpsertFile(path, int64(len(path)), 1, 10, 0, 0, []uint64{1}, "h264", 0, 0, nil); err != nil {
			t.Fatal(err)
		}
		var frames [][]float32
		for _, a := range axes {
			frames = append(frames, basis(dim, a))
		}
		if err := d.UpdateNeuralEmbeddings(path, neural.PackEmbeddings(frames)); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{"/v/a.mp4", "/v/bb.mp4", "/v/ccc.mp4"} {
		add(p, 384, 0, 1) // two frames each: e0 and e1
	}
	add("/v/clipsized.mp4", 512, 2, 2) // wrong size for the model: must not skew the mean

	mean, frames, err := d.SampleNeuralMean(100)
	if err != nil {
		t.Fatal(err)
	}
	if frames != 6 || len(mean) != 384 {
		t.Fatalf("want 6 frames of dim 384, got %d frames of dim %d", frames, len(mean))
	}
	if math.Abs(float64(mean[0])-0.5) > 1e-6 || math.Abs(float64(mean[1])-0.5) > 1e-6 || mean[2] != 0 {
		t.Errorf("mean should be (0.5, 0.5, 0, ...), got %v %v %v", mean[0], mean[1], mean[2])
	}
	again, _, _ := d.SampleNeuralMean(100)
	for i := range mean {
		if mean[i] != again[i] {
			t.Fatal("sampling must be deterministic so repeated scans agree")
		}
	}
	empty := openTestDB(t)
	if m, n, err := empty.SampleNeuralMean(100); err != nil || m != nil || n != 0 {
		t.Errorf("empty library: got %v %d %v", m, n, err)
	}
}

// The retired model is no longer selectable, but older libraries still hold its rows. Deleting a
// file must remove them too, or the database slowly fills with orphans.
func TestDeletingFilesAlsoRemovesRetiredModelRows(t *testing.T) {
	d := openTestDB(t)
	add := func(path string) int64 {
		if err := d.UpsertFile(path, int64(len(path)), 1, 10, 0, 0, []uint64{1}, "h264", 0, 0, nil); err != nil {
			t.Fatal(err)
		}
		for model, dim := range map[string]int{neural.LegacyModelID: 512, neural.ModelDINOv2Small: 384} {
			v := make([]float32, dim)
			v[0] = 1
			if err := d.SetNeuralModel(model); err != nil {
				t.Fatal(err)
			}
			if err := d.UpdateNeuralEmbeddings(path, neural.PackEmbeddings([][]float32{v})); err != nil {
				t.Fatal(err)
			}
		}
		rec, _ := d.GetFileByPath(path)
		return rec.ID
	}
	rows := func(id int64) (n int) {
		for _, m := range neural.StoredModelIDs() {
			var c int
			d.conn.QueryRow("SELECT COUNT(*) FROM "+embeddingsShadowTable+" WHERE dataset_id = ?", datasetIDForFileModel(id, m)).Scan(&c)
			n += c
		}
		return n
	}

	a, b := add("/v/a.mp4"), add("/v/b.mp4")
	if rows(a) != 2 || rows(b) != 2 {
		t.Fatalf("setup: want 2 rows per file (one per namespace), got %d and %d", rows(a), rows(b))
	}
	if err := d.DeleteFile("/v/a.mp4"); err != nil {
		t.Fatal(err)
	}
	if rows(a) != 0 {
		t.Errorf("DeleteFile left %d embedding rows behind", rows(a))
	}
	if n, err := d.DeleteFiles([]string{"/v/b.mp4"}); err != nil || n != 1 {
		t.Fatalf("DeleteFiles: %d %v", n, err)
	}
	if rows(b) != 0 {
		t.Errorf("DeleteFiles left %d embedding rows behind", rows(b))
	}
}
