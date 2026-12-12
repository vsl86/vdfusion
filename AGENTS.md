# VDFusion Architecture & Guardrails

## 1. Frontend Routing: `isWails` vs `isWailsApp` (`frontend/src/api.ts`)
- `isWailsApp` (`!!window.go`) means running inside the macOS desktop shell (WKWebView).
- `isWails` (`connConfig.mode === 'local' && isWailsApp`) means using the local Mac database/backend.
- **Data / DB / Backend calls** (`GetSettings`, `GetStats`, `SwitchNeuralModel`, `GetServerNeuralStatus`) MUST check `isWails` so Remote Mode queries the remote server rather than the local Mac's DB.
- **Native OS / Hardware calls** (`SaveLogToFile`, `SaveSuspiciousFiles`, `GetLocalNeuralStatus`, `StartLocalNeuralServerForModel`) MUST check `isWailsApp && window.go?.main?.App?...` so they work in both Local and Remote desktop modes. Never rely on `<a download>` with `Blob` URLs inside WKWebView without a native `runtime.SaveFileDialog` path.

## 2. Settings & Status Performance (`internal/db/db.go`, `ScanSettings.vue`)
- Keep Settings endpoints (`/api/settings`, `/api/neural/local-status`) free of aggregate SQL table scans.
- Place aggregate library counts (`embedding_counts`) in `Database.GetStats()`, using B-tree range predicates (`dataset_id >= '0' AND dataset_id < ':'` and `prefix <= dataset_id < prefixEnd`) with in-memory cache invalidation on writes/deletes.

## 3. Multi-Model Neural Embeddings (`internal/db/db.go`, `internal/engine/walker.go`)
- Store embeddings per model namespace (`<fileID>` for `clip-vit-b32`, `<modelID>:<fileID>` for other models) so switching models never wipes cached embeddings.
- Before indexing or enriching, verify the neural backend's `/info` `model_id` matches `cfg.NeuralModel` (and switch if needed) so embeddings from one model are never written into another model's namespace.
- Clear `ComparisonEngine.embCache` at the start of `Compare()` so consecutive scans after a model switch never read stale vectors.

## 4. Docker FFmpeg ABI Alignment (`Dockerfile`)
- Keep the Go CGO builder (`golang:1.26-alpine3.23`) and runtime (`alpine:3.23`) pinned to the exact same Alpine minor version so `ffmpeg-dev` and `ffmpeg` share identical `.so` versions.

## 5. Ephemeral Log Persistence (`internal/version/version.go`, `frontend/src/api.ts`)
- Bind RxDB `activity_logs` and `system_logs` session sync to `${instance_id}:${boot_id}` where `boot_id` (`version.BootID`) is generated once per backend process start. Logs must persist across UI/desktop restarts and clear only when the backend server/container restarts.
