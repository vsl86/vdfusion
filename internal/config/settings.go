package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"vdfusion/internal/neural"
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
	// CenterEmbeddings subtracts the library's average frame from every embedding before they are
	// compared, which removes the look all videos share (set, skin tones, studio lighting). It
	// shifts the score scale, so thresholds need re-tuning when it is switched.
	CenterEmbeddings bool `json:"neural_center_embeddings"`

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
		settings: DefaultSettings(),
	}
	sm.Load()
	return sm
}

// DefaultSettings is the single source of truth for factory defaults,
// used both for first run and for "Reset Settings to Defaults".
func DefaultSettings() Settings {
	return Settings{
		FilterByDuration:          false,
		Percent:                   96,
		PercentDurationDifference: 20,
		Thumbnails:                7,
		Concurrency:               4,
		AutoFetchThumbnails:       true,
		RecheckSuspicious:         false,
		ShowMediaInfo:             true,
		ShowSimilarity:            true,
		ShowThumbnails:            true,
		CleanupOrphans:            false,
		NeuralBackendURL:          "http://127.0.0.1:8765",
		NeuralModel:               neural.DefaultModelID,
		NeuralPhashGate:           60,
		LocalNeuralPort:           8765,
	}
}

// normalizeModel maps a model that is unknown or no longer offered (for example the retired
// CLIP model in an old settings file) to the default, so nothing downstream sees it.
func normalizeModel(id string) string {
	for _, spec := range neural.ListModelSpecs() {
		if spec.ID == id {
			return id
		}
	}
	return neural.DefaultModelID
}

func (sm *SettingsManager) Load() {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	data, err := os.ReadFile(sm.filePath)
	if err == nil {
		_ = json.Unmarshal(data, &sm.settings)
	}
	sm.settings.NeuralModel = normalizeModel(sm.settings.NeuralModel)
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
	s.NeuralModel = normalizeModel(s.NeuralModel)
	sm.mu.Lock()
	sm.settings = s
	sm.mu.Unlock()
	return sm.Save()
}

func (sm *SettingsManager) Reset() error {
	return sm.Update(DefaultSettings())
}
