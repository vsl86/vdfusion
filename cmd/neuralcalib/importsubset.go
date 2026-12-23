package main

import (
	"bufio"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/viant/sqlite-vec/vector"

	"vdfusion/internal/db"
	"vdfusion/internal/neural"
)

// subsetFile is one line of the extraction a server-side read-only script prints: the file's
// metadata plus the raw stored frame embeddings of each model.
type subsetFile struct {
	Path     string   `json:"path"`
	Size     int64    `json:"size"`
	Modified int64    `json:"modified"`
	Duration float64  `json:"duration"`
	Width    int      `json:"width"`
	Height   int      `json:"height"`
	Codec    string   `json:"codec"`
	Bitrate  int64    `json:"bitrate"`
	FPS      float64  `json:"fps"`
	Hash     string   `json:"hash"`
	PHashes  string   `json:"phashes"`
	CLIP     []string `json:"clip-vit-b32"`
	DINO     []string `json:"dinov2-vits14"`
}

type blacklistGroup struct {
	Label  string   `json:"label"`
	Hashes []string `json:"hashes"`
}

func decodeFrames(blobs []string) ([][]float32, error) {
	frames := make([][]float32, 0, len(blobs))
	for _, b := range blobs {
		raw, err := base64.StdEncoding.DecodeString(b)
		if err != nil {
			return nil, err
		}
		v, err := vector.DecodeEmbedding(raw)
		if err != nil {
			return nil, err
		}
		frames = append(frames, v)
	}
	return frames, nil
}

// importSubset builds a small database, in the app's own storage format, from an extraction,
// recreating the blacklist groups whose files were exported.
func importSubset(jsonlPath, blacklistPath, outPath string, w io.Writer) error {
	f, err := os.Open(jsonlPath)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := os.Stat(outPath); err == nil {
		return fmt.Errorf("%s already exists; refusing to overwrite", outPath)
	}
	d, err := db.New(outPath)
	if err != nil {
		return err
	}
	defer d.Close()

	have := map[string]bool{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	n := 0
	for sc.Scan() {
		var sf subsetFile
		if err := json.Unmarshal(sc.Bytes(), &sf); err != nil {
			return fmt.Errorf("line %d: %w", n+1, err)
		}
		raw, err := base64.StdEncoding.DecodeString(sf.PHashes)
		if err != nil {
			return err
		}
		hashes := make([]uint64, len(raw)/8)
		for i := range hashes {
			hashes[i] = binary.LittleEndian.Uint64(raw[i*8:])
		}
		if err := d.UpsertFile(sf.Path, sf.Size, sf.Modified, sf.Duration, sf.Width, sf.Height, hashes, sf.Codec, sf.Bitrate, sf.FPS, nil); err != nil {
			return err
		}
		for _, m := range []struct {
			id    string
			blobs []string
		}{{neural.ModelCLIPViTB32, sf.CLIP}, {neural.ModelDINOv2Small, sf.DINO}} {
			frames, err := decodeFrames(m.blobs)
			if err != nil {
				return fmt.Errorf("%s: %w", sf.Path, err)
			}
			if err := d.SetNeuralModel(m.id); err != nil {
				return err
			}
			if err := d.UpdateNeuralEmbeddings(sf.Path, neural.PackEmbeddings(frames)); err != nil {
				return err
			}
		}
		have[sf.Hash] = true
		n++
	}
	if err := sc.Err(); err != nil {
		return err
	}
	if err := d.SetNeuralModel(neural.ModelDINOv2Small); err != nil {
		return err
	}

	groups := 0
	if blacklistPath != "" {
		raw, err := os.ReadFile(blacklistPath)
		if err != nil {
			return err
		}
		var bl []blacklistGroup
		if err := json.Unmarshal(raw, &bl); err != nil {
			return err
		}
		for _, g := range bl {
			var present []string
			for _, h := range g.Hashes {
				if have[h] {
					present = append(present, h)
				}
			}
			if len(present) >= 2 {
				if err := d.AddIgnoredGroup(g.Label, present); err != nil {
					return err
				}
				groups++
			}
		}
	}
	fmt.Fprintf(w, "imported %d files with both models, %d blacklist groups -> %s\n", n, groups, outPath)
	return nil
}
