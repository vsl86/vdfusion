package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

type Settings struct {
	IncludeList []string `json:"include_list"`
	BlackList   []string `json:"black_list"`

	FilterByDuration          bool    `json:"filter_by_duration"`
	Percent                   float64 `json:"percent"`
	PercentDurationDifference float64 `json:"percent_duration_difference"`
	DurationDifferenceMinSec  float64 `json:"duration_difference_min_seconds"`
	DurationDifferenceMaxSec  float64 `json:"duration_difference_max_seconds"`

	FilterByFileSize bool  `json:"filter_by_file_size"`
	MinimumFileSize  int64 `json:"minimum_file_size"`
	MaximumFileSize  int64 `json:"maximum_file_size"`

	Thumbnails  int `json:"thumbnails"`
	Concurrency int `json:"concurrency"`

	AutoFetchThumbnails bool `json:"auto_fetch_thumbnails"`
	RecheckSuspicious   bool `json:"recheck_suspicious"`

	ShowMediaInfo  bool `json:"show_media_info"`
	ShowSimilarity bool `json:"show_similarity"`
	ShowThumbnails bool `json:"show_thumbnails"`

	CleanupOrphans bool `json:"cleanup_orphans"`

	DebugLogging bool `json:"debug_logging"`

	// Neural backend — remote CLIP ViT-B/32 or DINOv2-Small ONNX/CoreML service
	NeuralBackendEnabled bool    `json:"neural_backend_enabled"`
	NeuralBackendURL     string  `json:"neural_backend_url"`
	NeuralModel          string  `json:"neural_model"`
	NeuralPhashGate      float64 `json:"neural_phash_gate"`

	// Apple Silicon / macOS Native CoreML backend
	LocalNeuralEngine    bool `json:"local_neural_engine"`
	LocalNeuralLANServer bool `json:"local_neural_lan_server"`
	LocalNeuralPort      int  `json:"local_neural_port"`
}

type SettingsManager struct {
	mu       sync.RWMutex
	settings Settings
	filePath string
}

func NewSettingsManager(filePath string) *SettingsManager {
	sm := &SettingsManager{
		filePath: filePath,
		settings: Settings{
			FilterByDuration:          false,
			Percent:                   96,
			PercentDurationDifference: 20,
			Thumbnails:                4,
			Concurrency:               4,
			AutoFetchThumbnails:       true,
			RecheckSuspicious:         false,
			ShowMediaInfo:             true,
			ShowSimilarity:            true,
			ShowThumbnails:            true,
			CleanupOrphans:            false,
			NeuralBackendURL:          "http://127.0.0.1:8765",
			NeuralModel:               "clip-vit-b32",
			NeuralPhashGate:           60,
			LocalNeuralPort:           8765,
		},
	}
	sm.Load()
	return sm
}

func (sm *SettingsManager) Load() {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	data, err := os.ReadFile(sm.filePath)
	if err == nil {
		_ = json.Unmarshal(data, &sm.settings)
	}
}

func (sm *SettingsManager) Save() error {
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	data, err := json.MarshalIndent(sm.settings, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(sm.filePath), 0755); err != nil {
		return err
	}
	return os.WriteFile(sm.filePath, data, 0644)
}

func (sm *SettingsManager) Get() Settings {
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	return sm.settings
}

func (sm *SettingsManager) Update(s Settings) error {
	sm.mu.Lock()
	sm.settings = s
	sm.mu.Unlock()
	return sm.Save()
}

func (sm *SettingsManager) Reset() error {
	defaults := Settings{
		FilterByDuration:          false,
		Percent:                   96,
		PercentDurationDifference: 20,
		Thumbnails:                13,
		Concurrency:               4,
		AutoFetchThumbnails:       true,
		RecheckSuspicious:         false,
		ShowMediaInfo:             true,
		ShowSimilarity:            true,
		ShowThumbnails:            true,
		CleanupOrphans:            false,
		NeuralBackendURL:          "http://127.0.0.1:8765",
		NeuralModel:               "clip-vit-b32",
		NeuralPhashGate:           60,
		LocalNeuralPort:           8765,
	}
	return sm.Update(defaults)
}
