package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"github.com/viant/sqlite-vec/vector"

	"vdfusion/internal/db"
	"vdfusion/internal/neural"
)

func encodedFrames(t *testing.T, frames [][]float32) []string {
	t.Helper()
	out := make([]string, len(frames))
	for i, f := range frames {
		raw, err := vector.EncodeEmbedding(f)
		if err != nil {
			t.Fatal(err)
		}
		out[i] = base64.StdEncoding.EncodeToString(raw)
	}
	return out
}

func TestImportSubsetRoundTrip(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	dir := t.TempDir()

	ph := make([]byte, 16)
	binary.LittleEndian.PutUint64(ph, 0xDEADBEEF)
	binary.LittleEndian.PutUint64(ph[8:], 42)

	var lines bytes.Buffer
	hashes := map[string]string{}
	dino := map[string][][]float32{}
	for i, name := range []string{"/a.mp4", "/b.mp4", "/c.mp4"} {
		size, mod := int64(1000+i), int64(7)
		hash := identifierHash(size, mod)
		hashes[name] = hash
		d, c := timeline(r), timeline(r)
		dino[name] = d
		rec := map[string]any{
			"path": name, "size": size, "modified": mod, "duration": 61.5, "width": 640, "height": 480,
			"codec": "h264", "bitrate": 1000, "fps": 25.0, "hash": hash,
			"phashes":       base64.StdEncoding.EncodeToString(ph),
			"clip-vit-b32":  encodedFrames(t, c),
			"dinov2-vits14": encodedFrames(t, d),
		}
		b, _ := json.Marshal(rec)
		lines.Write(b)
		lines.WriteByte('\n')
	}
	jsonl := filepath.Join(dir, "subset.jsonl")
	if err := os.WriteFile(jsonl, lines.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	bl := []blacklistGroup{
		{Label: "x", Hashes: []string{hashes["/a.mp4"], hashes["/b.mp4"]}},
		{Label: "y", Hashes: []string{hashes["/a.mp4"], "HASH-NOT-EXPORTED"}}, // only one file present: skipped
	}
	blPath := filepath.Join(dir, "bl.json")
	raw, _ := json.Marshal(bl)
	if err := os.WriteFile(blPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	out := filepath.Join(dir, "mini.db")
	var msg bytes.Buffer
	if err := importSubset(jsonl, blPath, out, &msg); err != nil {
		t.Fatal(err)
	}

	d, err := db.OpenReadOnly(out)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	d.UseModelInMemory(neural.ModelDINOv2Small)
	rec, err := d.GetFileByPath("/b.mp4")
	if err != nil || rec == nil {
		t.Fatalf("file missing: %v", err)
	}
	if rec.GetIdentifierHash() != hashes["/b.mp4"] || len(rec.PHashV2s) != 2 || rec.PHashV2s[0] != 0xDEADBEEF {
		t.Errorf("metadata not preserved: %+v", rec)
	}
	if len(rec.NeuralEmbeddings) != 6 || len(rec.NeuralEmbeddings[0]) != 16 || rec.NeuralEmbeddings[2][3] != dino["/b.mp4"][2][3] {
		t.Errorf("DINOv2 frames not preserved")
	}
	d.UseModelInMemory(neural.ModelCLIPViTB32)
	if rec, _ := d.GetFileByPath("/b.mp4"); len(rec.NeuralEmbeddings) != 6 {
		t.Errorf("CLIP frames missing")
	}
	groups, err := d.GetIgnoredGroups()
	if err != nil || len(groups) != 1 {
		t.Errorf("want exactly the one complete blacklist group, got %d (err=%v)", len(groups), err)
	}
	if err := importSubset(jsonl, blPath, out, &msg); err == nil {
		t.Error("must refuse to overwrite an existing database")
	}
}

// identifierHash mirrors how the app derives a file's identity from its size and mtime.
func identifierHash(size, modified int64) string {
	return db.FileRecord{Size: size, Modified: modified}.GetIdentifierHash()
}
