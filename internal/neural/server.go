package neural

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
	"time"
)

var (
	serverMu      sync.Mutex
	srv           *http.Server
	srvAddr       string
	activeModelID = DefaultModelID
)

// StartServer starts the neural HTTP server with the default model.
func StartServer(bindAddr string) error {
	return StartServerForModel(bindAddr, DefaultModelID)
}

// StartServerForModel starts the neural HTTP server on bindAddr using the specified modelID.
func StartServerForModel(bindAddr, modelID string) error {
	spec, err := GetModelSpec(modelID)
	if err != nil {
		return err
	}

	serverMu.Lock()
	defer serverMu.Unlock()

	if !IsCoreMLLoaded() || GetLoadedModelSpec().ID != spec.ID {
		mPath := GetModelPathFor(spec.ID)
		if mPath == "" {
			return fmt.Errorf("neural model %s is not downloaded yet", spec.ID)
		}
		if IsCoreMLLoaded() {
			CloseCoreML()
		}
		if err := InitCoreMLWithSpec(mPath, spec); err != nil {
			return fmt.Errorf("failed to load CoreML model %s: %w", spec.ID, err)
		}
		activeModelID = spec.ID
	}

	if srv != nil {
		return nil // already running (and model is now synced)
	}

	mux := http.NewServeMux()

	// GET /health
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if !IsCoreMLLoaded() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "error", "message": "model not loaded"})
			return
		}
		loaded := GetLoadedModelSpec()
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":        "ok",
			"model_id":      loaded.ID,
			"model":         loaded.Name,
			"embedding_dim": loaded.EmbeddingDim,
		})
	})

	// GET /info
	mux.HandleFunc("/info", func(w http.ResponseWriter, r *http.Request) {
		loaded := GetLoadedModelSpec()
		if loaded.ID == "" {
			loaded, _ = GetModelSpec(activeModelID)
		}
		var available []string
		var supported []string
		for _, s := range ListModelSpecs() {
			supported = append(supported, s.ID)
			if IsModelDownloadedFor(s.ID) {
				available = append(available, s.ID)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":           "ok",
			"model_id":         loaded.ID,
			"model":            loaded.Name,
			"embedding_dim":    loaded.EmbeddingDim,
			"input_size":       loaded.InputSize,
			"available_models": available,
			"supported_models": supported,
			"device":           "Apple Neural Engine (ANE)",
			"batch_size":       1,
			"backend":          "coreml-native",
		})
	})

	// POST /switch-model
	mux.HandleFunc("/switch-model", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			ModelID string `json:"model_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, fmt.Sprintf("invalid json: %v", err), http.StatusBadRequest)
			return
		}
		targetSpec, err := GetModelSpec(req.ModelID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mPath := GetModelPathFor(targetSpec.ID)
		if mPath == "" {
			http.Error(w, fmt.Sprintf("model %s is not downloaded", targetSpec.ID), http.StatusNotFound)
			return
		}
		if GetLoadedModelSpec().ID != targetSpec.ID {
			if IsCoreMLLoaded() {
				CloseCoreML()
			}
			if err := InitCoreMLWithSpec(mPath, targetSpec); err != nil {
				http.Error(w, fmt.Sprintf("failed to load model %s: %v", targetSpec.ID, err), http.StatusInternalServerError)
				return
			}
			activeModelID = targetSpec.ID
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":        "ok",
			"model_id":      targetSpec.ID,
			"model":         targetSpec.Name,
			"embedding_dim": targetSpec.EmbeddingDim,
		})
	})

	// POST /embed
	mux.HandleFunc("/embed", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}

		if err := r.ParseMultipartForm(64 << 20); err != nil {
			http.Error(w, fmt.Sprintf("invalid multipart form: %v", err), http.StatusBadRequest)
			return
		}

		if r.MultipartForm == nil || r.MultipartForm.File == nil {
			http.Error(w, "no multipart files uploaded", http.StatusBadRequest)
			return
		}

		fileHeaders := r.MultipartForm.File["images"]
		if len(fileHeaders) == 0 {
			http.Error(w, "no 'images' files in form data", http.StatusBadRequest)
			return
		}

		images := make([][]byte, 0, len(fileHeaders))
		for _, fh := range fileHeaders {
			f, err := fh.Open()
			if err != nil {
				http.Error(w, fmt.Sprintf("open file %s: %v", fh.Filename, err), http.StatusBadRequest)
				return
			}
			data, err := io.ReadAll(f)
			_ = f.Close()
			if err != nil {
				http.Error(w, fmt.Sprintf("read file %s: %v", fh.Filename, err), http.StatusBadRequest)
				return
			}
			images = append(images, data)
		}

		embeddings, err := EmbedImages(images)
		if err != nil {
			http.Error(w, fmt.Sprintf("inference error: %v", err), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"embeddings": embeddings,
		})
	})

	listener, err := net.Listen("tcp", bindAddr)
	if err != nil {
		return fmt.Errorf("failed to bind %s: %w", bindAddr, err)
	}

	actualAddr := listener.Addr().String()
	srvAddr = actualAddr

	s := &http.Server{
		Handler:      mux,
		ReadTimeout:  60 * time.Second,
		WriteTimeout: 60 * time.Second,
	}
	srv = s

	go func() {
		_ = s.Serve(listener)
	}()

	return nil
}

// StopServer shuts down the HTTP server.
func StopServer() error {
	serverMu.Lock()
	defer serverMu.Unlock()

	if srv == nil {
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	err := srv.Shutdown(ctx)
	srv = nil
	srvAddr = ""
	return err
}

// IsServerRunning returns true if the local HTTP server is running.
func IsServerRunning() bool {
	serverMu.Lock()
	defer serverMu.Unlock()
	return srv != nil
}

// GetServerAddr returns the bound address of the server.
func GetServerAddr() string {
	serverMu.Lock()
	defer serverMu.Unlock()
	return srvAddr
}

// GetLocalIPs returns non-loopback IPv4 addresses of this machine.
func GetLocalIPs() []string {
	var ips []string
	ifaces, err := net.Interfaces()
	if err != nil {
		return ips
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip != nil && !ip.IsLoopback() && ip.To4() != nil {
				ips = append(ips, ip.String())
			}
		}
	}
	return ips
}

