<template>
  <!-- Compact sidebar mode (Scanner tab) -->
  <div v-if="compact" class="card">
    <div class="card-body" style="padding: 16px">
      <h3>Quick Settings</h3>

      <!-- SIMILARITY -->
      <div class="section-label">Comparison</div>
      <div style="margin-bottom: 24px;">
        <div class="filter-row" style="margin-bottom: 8px;">
          <span>Similarity Threshold</span>
        </div>
        <SliderFine v-model="settings.percent" :min="60" :max="100" :step="0.1" suffix="%" />
      </div>

      <div style="margin-bottom: 16px;">
        <div class="filter-row" style="margin-bottom: 8px;">
          <span>Duration Difference</span>
        </div>
        <SliderFine v-model="settings.percent_duration_difference" :min="0" :max="100" :step="0.1" suffix="%" />
      </div>

      <button class="manage-bl-btn" :class="{ success: saveSuccess }"
        style="margin-top:14px; background: var(--accent); border-color: var(--accent); color: white; border-radius: var(--radius-xs); width: 100%; transition: all 0.3s ease;"
        :disabled="!isDirty || saveSuccess" @click="save">
        {{ saveSuccess ? '✓ Saved' : 'Save' }}
      </button>

      <button class="add-dir-btn" style="margin-top:10px" @click="$emit('openSettings')">
        All Settings →
      </button>
    </div>
  </div>

  <!-- Full settings page mode -->
  <div v-else class="settings-page">
    <div class="dashboard-header"
      style="display: flex; justify-content: space-between; align-items: center; margin-bottom: 24px;">
      <div>
        <h1>Settings</h1>
        <p>Configure scan behaviour, thresholds, and filters.</p>
      </div>
      <div style="display: flex; flex-direction: column; align-items: flex-end; gap: 8px;">
        <button class="action-btn primary" :class="{ success: saveSuccess }"
          style="min-width: 120px; transition: all 0.3s ease;" :disabled="!isDirty || saveSuccess" @click="save">
          {{ saveSuccess ? '✓ Saved' : 'Save' }}
        </button>
        <div v-if="versionInfo" class="version-display" style="font-size: 11px; color: var(--text-muted);">
          Version: {{ versionInfo.current }}
          <button class="check-update-btn" @click="checkUpdates" :disabled="updateLoading"
            style="margin-left: 8px; background: none; border: 1px solid var(--border); border-radius: 4px; padding: 2px 6px; cursor: pointer; color: var(--text-muted);">
            {{ updateLoading ? '...' : 'Check Updates' }}
          </button>
          <div v-if="updateAvailable" style="margin-top: 6px;">
            <a :href="updateAvailable.url" target="_blank"
              style="color: var(--accent); text-decoration: none; font-weight: 600;">
              🚀 Update Available: {{ updateAvailable.latest }}
            </a>
          </div>
        </div>
      </div>
    </div>

    <div class="card mb-3">
      <div class="card-header">Scan Configuration</div>
      <div class="card-body">
        <div class="setting-group">
          <h4>Thresholds & Filters</h4>
          <div class="setting-row">
            <div class="filter-row" style="margin-top: 0; margin-bottom: 12px;">
              <span style="font-weight: 500;">Similarity Threshold</span>
            </div>
            <SliderFine v-model="settings.percent" :min="50" :max="100" :step="0.1" suffix="%" />
          </div>
          <div class="setting-row" style="margin-top: 24px;">
            <div class="filter-row" style="margin-top: 0; margin-bottom: 12px;">
              <span style="font-weight: 500;">Duration Difference</span>
            </div>
            <SliderFine v-model="settings.percent_duration_difference" :min="0" :max="100" :step="0.1" suffix="%" />
          </div>
          <div class="setting-row">
            <label class="filter-check">
              <input type="checkbox" v-model="settings.filter_by_duration" />
              Limit time difference
            </label>
            <div v-if="settings.filter_by_duration" class="impact-preview" style="margin-top: 8px;">
              <span class="impact-icon">⏱️</span>
              <div class="impact-content">
                <strong>Duration Filtering Active</strong>
                <p>Videos will only be matched if their lengths are within this absolute range.</p>
              </div>
            </div>

            <div v-if="settings.filter_by_duration" style="margin-top: 8px; padding-left: 24px">
              <div class="setting-row">
                <label>Duration Diff Min (Sec)</label>
                <NumberInput v-model="settings.duration_difference_min_seconds" :min="0" />
              </div>
              <div class="setting-row">
                <label>Duration Diff Max (Sec)</label>
                <NumberInput v-model="settings.duration_difference_max_seconds" :min="0" />
              </div>
            </div>
          </div>

          <div class="setting-row" style="margin-top: 10px">
            <label class="filter-check">
              <input type="checkbox" v-model="settings.filter_by_file_size" />
              Filter by file size
            </label>
            <div v-if="settings.filter_by_file_size" class="impact-preview" style="margin-top: 8px;">
              <span class="impact-icon">ℹ️</span>
              <div class="impact-content">
                <strong>File Size Filtering Active</strong>
                <p>Videos outside these size limits will be completely ignored during the scan.</p>
              </div>
            </div>

            <div v-if="settings.filter_by_file_size" style="margin-top: 8px; padding-left: 24px">
              <div class="setting-row">
                <label>Min File Size (MB)</label>
                <NumberInput v-model="minSizeMB" :min="0" :step="1" />
              </div>
              <div class="setting-row">
                <label>Max File Size (MB)</label>
                <NumberInput v-model="maxSizeMB" :min="0" :step="1" />
              </div>
            </div>

            <label class="filter-check" style="margin-top: 12px">
              <input type="checkbox" v-model="settings.recheck_suspicious" />
              Recheck Suspicious Files
            </label>
            <div v-if="settings.recheck_suspicious" class="impact-preview warning" style="margin-top: 8px;">
              <span class="impact-icon">⚠️</span>
              <div class="impact-content">
                <strong>Recheck Enabled</strong>
                <p>This will clear the ignored status on previously marked false positives.</p>
              </div>
            </div>

            <label class="filter-check" style="margin-top: 12px">
              <input type="checkbox" v-model="settings.cleanup_orphans" />
              Cleanup missing files from library
            </label>
            <div v-if="settings.cleanup_orphans" class="impact-preview danger" style="margin-top: 8px;">
              <span class="impact-icon">🗑️</span>
              <div class="impact-content">
                <strong>Destructive Action</strong>
                <p>Removes records for files not found during scan. It might affect files on currently disconnected
                  network mounts.</p>
              </div>
            </div>
          </div>
        </div>

        <div class="setting-group">
          <div class="setting-row">
            <label>Count of Thumbnails (per file)</label>
            <NumberInput v-model="settings.thumbnails" :min="1" :max="32" />
            <div v-if="scanImpact" class="impact-preview" :class="scanImpact.level">
              <span class="impact-icon">{{ scanImpact.icon }}</span>
              <div class="impact-content">
                <strong>{{ scanImpact.title }}</strong>
                <p>{{ scanImpact.message }}</p>
              </div>
            </div>
            <small v-else>Number of frames extracted for the comparison engine. Note: The results UI only displays a maximum of 7 thumbnails.</small>
          </div>

          <div class="setting-row">
            <label>Scan Concurrency (Worker Threads)</label>
            <NumberInput v-model="settings.concurrency" :min="1" :max="16" />
            <small>Lower this if you experience "Resource temporarily unavailable" errors</small>
          </div>
          <div class="setting-row">
            <label class="filter-check">
              <input type="checkbox" v-model="settings.auto_fetch_thumbnails" />
              Auto-fetch thumbnails in results
            </label>
            <small style="display:block; margin-top:4px">If disabled, you'll need to click a button to load thumbnails
              for each group.</small>
          </div>
          <div class="setting-row" style="margin-top: 12px; padding-top: 12px; border-top: 1px dashed var(--border);">
            <label class="filter-check" style="color: var(--danger);">
              <input type="checkbox" v-model="settings.debug_logging" />
              Enable Backend Debug Logging
            </label>
            <div v-if="settings.debug_logging" class="impact-preview danger" style="margin-top: 8px;">
              <span class="impact-icon">🐞</span>
              <div class="impact-content">
                <strong>Verbose Output</strong>
                <p>Only check this if diagnosing issues. It prints heavy verbose output to the terminal.</p>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- Include List -->
    <div class="card mb-3">
      <div class="card-header">Search Directories</div>
      <div class="card-body" style="display:block; padding: 16px">
        <div v-for="(path, i) in settings.include_list" :key="'inc-' + i" class="path-row">
          <PathInput v-model="settings.include_list[i]" placeholder="/path/to/videos" />
          <button class="icon-btn" @click="openPicker('include', i)" title="Browse">📂</button>
          <button class="icon-btn danger" @click="removePath('include', i)">×</button>
        </div>
        <button class="btn secondary btn-small" @click="addPath('include')">+ Add Directory</button>
      </div>
    </div>

    <!-- Blacklist List -->
    <div class="card mb-3">
      <div class="card-header">Blacklisted Directories</div>
      <div class="card-body" style="display:block; padding: 16px">
        <div v-for="(p, i) in settings.black_list" :key="'bl-' + i" class="path-row">
          <PathInput v-model="settings.black_list[i]" placeholder="/path/to/exclude" />
          <button class="icon-btn" @click="openPicker('exclude', i)" title="Browse">📂</button>
          <button class="icon-btn danger" @click="removePath('exclude', i)">×</button>
        </div>
        <button class="btn secondary btn-small" @click="addPath('exclude')">+ Add Directory</button>
      </div>
    </div>

    <!-- Global DirPicker -->
    <DirPicker v-if="pickerVisible" :initial-path="pickerTargetValue" @close="pickerVisible = false"
      @select="onDirSelected" />

    <!-- Neural Backend Configuration -->
    <div class="card mb-3">
      <div class="card-header">Neural Backend (Vision Embeddings)</div>
      <div class="card-body" style="display:block; padding: 16px">
        <!-- Model Selector -->
        <div class="setting-row" style="margin-bottom: 16px;">
          <label style="font-weight: 500;">Vision Model</label>
          <select v-model="settings.neural_model" class="remote-url-input" style="margin-top: 6px; width: 100%; max-width: 440px;">
            <option value="clip-vit-b32">CLIP ViT-B/32 (Default, 512-d)</option>
            <option value="dinov2-vits14">DINOv2 (vits14, 384-d)</option>
          </select>
          <small style="display: block; margin-top: 6px; color: var(--text-secondary);">
            <template v-if="(settings.neural_model || 'clip-vit-b32') === 'dinov2-vits14'">
              DINOv2-Small separates true duplicates cleanly from unrelated scenes. Recommended similarity threshold: <strong>85%–92%</strong>.
            </template>
            <template v-else>
              CLIP ViT-B/32 is the classic 512-d encoder. Recommended similarity threshold: <strong>95%–96%</strong>.
            </template>
          </small>

        </div>

        <!-- Apple Silicon Native CoreML Section (Visible on Mac ARM64) -->
        <div v-if="localNeuralStatus.supported" class="local-neural-section" style="margin-bottom: 20px; padding-bottom: 16px; border-bottom: 1px solid var(--border-color, #e2e8f0);">
          <div style="display: flex; align-items: center; justify-content: space-between; margin-bottom: 8px;">
            <div style="display: flex; align-items: center; gap: 8px;">
              <span style="font-size: 1.2rem;">🍏</span>
              <strong>Apple Silicon Neural Engine (CoreML/ANE)</strong>
            </div>
            <span v-if="selectedModelDownloaded" class="badge" style="background: rgba(16, 185, 129, 0.15); color: #10b981; padding: 2px 8px; border-radius: 4px; font-size: 0.8rem; font-weight: 500;">{{ selectedModelSpec.name }} Ready</span>
            <span v-else class="badge" style="background: rgba(239, 68, 68, 0.15); color: #ef4444; padding: 2px 8px; border-radius: 4px; font-size: 0.8rem; font-weight: 500;">{{ selectedModelSpec.name }} Not Downloaded</span>
          </div>

          <p style="color: var(--text-secondary); font-size: 0.875rem; margin-bottom: 12px;">
            Runs {{ selectedModelSpec.name }} visual embeddings directly on your Mac's Apple Neural Engine with low memory footprint (batch size 1).
          </p>

          <!-- Model Download UI if not downloaded -->
          <div v-if="!selectedModelDownloaded" style="margin-top: 10px; padding: 12px; background: rgba(59, 130, 246, 0.05); border: 1px dashed rgba(59, 130, 246, 0.4); border-radius: 6px;">
            <div style="display: flex; align-items: center; justify-content: space-between;">
              <div>
                <strong>Download {{ selectedModelSpec.name }} (~{{ selectedModelSpec.approx_size_mb }} MB)</strong>
                <p style="font-size: 0.8rem; color: var(--text-secondary); margin: 2px 0 0 0;">
                  Downloads CoreML package to Application Support
                </p>
              </div>
              <button class="action-btn primary" style="padding: 6px 16px;" @click="startModelDownload" :disabled="downloadingModel">
                {{ downloadingModel ? 'Downloading...' : 'Download Model' }}
              </button>
            </div>
            <div v-if="downloadingModel" style="margin-top: 10px;">
              <div style="height: 6px; width: 100%; background: #e2e8f0; border-radius: 3px; overflow: hidden;">
                <div :style="{ width: `${downloadProgress.percent}%` }" style="height: 100%; background: #3b82f6; transition: width 0.3s ease;"></div>
              </div>
              <small style="display: block; margin-top: 4px; color: var(--text-secondary);">
                {{ downloadProgress.status }} ({{ downloadProgress.percent.toFixed(1) }}%)
              </small>
            </div>
          </div>

          <!-- Native Controls when model downloaded -->
          <div v-else style="display: flex; flex-direction: column; gap: 10px; margin-top: 10px;">
            <!-- "Use locally" only makes sense in local (Wails) mode -->
            <label v-if="!isRemote" class="filter-check">
              <input type="checkbox" v-model="settings.local_neural_engine" @change="onToggleLocalNeural" />
              Use Apple Silicon Neural Engine for this Mac
            </label>
            <p v-else style="font-size: 0.8rem; color: var(--text-secondary); margin: 0;">
              ℹ️ Running in remote mode — this Mac can serve as an Apple Neural Engine accelerator for your remote server.
            </p>

            <!-- LAN Sharing option — independent of local-use toggle -->
            <label class="filter-check" :style="isRemote ? '' : 'margin-left: 24px;'">
              <input type="checkbox" v-model="settings.local_neural_lan_server" @change="onToggleLanServer" />
              {{ isRemote ? "Share this Mac's Neural Engine over LAN (Remote Acceleration)" : "Share Neural Engine over Local Network (LAN)" }}
            </label>
            <div v-if="settings.local_neural_lan_server" :style="isRemote ? 'padding: 10px; background: rgba(16, 185, 129, 0.08); border-radius: 6px;' : 'margin-left: 48px; padding: 10px; background: rgba(16, 185, 129, 0.08); border-radius: 6px;'">
              <div style="font-size: 0.85rem; font-weight: 500; color: #10b981; margin-bottom: 4px;">
                LAN Offloading Active
              </div>
              <p style="font-size: 0.8rem; color: var(--text-secondary); margin: 0 0 8px 0;">
                Your remote VDFusion instance can use this Mac's Neural Engine:
              </p>
              <div v-for="ip in (localNeuralStatus.local_ips || [])" :key="ip" style="display: flex; align-items: center; gap: 8px; margin-bottom: 6px; flex-wrap: wrap;">
                <code style="background: rgba(0,0,0,0.06); padding: 2px 6px; border-radius: 4px;">http://{{ ip }}:{{ settings.local_neural_port || 8765 }}</code>
                <button class="action-btn secondary" style="padding: 2px 8px; font-size: 0.75rem;" @click="copyLanUrl(ip)">
                  {{ copiedUrl === `http://${ip}:${settings.local_neural_port || 8765}` ? 'Copied!' : 'Copy' }}
                </button>
                <button v-if="isRemote" class="action-btn primary" style="padding: 2px 8px; font-size: 0.75rem;" @click="useLanUrlAsBackend(ip)">
                  {{ settings.neural_backend_url === `http://${ip}:${settings.local_neural_port || 8765}` ? '✓ Active Backend' : 'Use as Backend' }}
                </button>
              </div>
            </div>
          </div>
        </div>

        <label class="filter-check">
          <input type="checkbox" v-model="settings.neural_backend_enabled" />
          Enable Neural Duplicate Matching
        </label>
        <div v-if="settings.neural_backend_enabled" class="impact-preview" style="margin-top: 8px;">
          <span class="impact-icon">🧠</span>
          <div class="impact-content">
            <strong>Neural vision analysis enabled</strong>
            <p v-if="settings.local_neural_engine && !isRemote">Running in-process / on local Apple Silicon Neural Engine (ANE).</p>
            <p v-else-if="isRemote && isMacLanUrl">Accelerating remote scan via this Mac's Apple Neural Engine over LAN.</p>
            <p v-else>Duplicate comparison will be offloaded to CLIP ViT-B/32 ONNX backend running on your host or LAN.</p>
          </div>
        </div>

        <div v-if="settings.neural_backend_enabled" style="margin-top: 16px; padding-left: 24px">
          <div class="setting-row" v-if="!settings.local_neural_engine || isRemote">
            <label>Backend Server URL</label>
            <div style="display: flex; gap: 8px; margin-top: 4px;">
              <input v-model="settings.neural_backend_url" class="remote-url-input" placeholder="http://192.168.1.10:8765" />
              <button class="action-btn secondary" style="padding: 0 16px; height: 36px;" @click="testNeuralBackendConnection" :disabled="neuralTestLoading">
                {{ neuralTestLoading ? 'Testing...' : 'Test Connection' }}
              </button>
            </div>
            <small style="display: block; margin-top: 6px; color: var(--text-secondary);">
              Make sure the model service is running on the target port before starting a scan.
            </small>
          </div>
          <div class="setting-row" v-else>
            <label>Backend Status</label>
            <p style="margin: 4px 0 0 0; font-size: 0.875rem; color: #10b981;">
              ✓ Using Local Apple Silicon Neural Engine (http://127.0.0.1:{{ settings.local_neural_port || 8765 }})
            </p>
          </div>

          <div v-if="neuralTestResult" class="test-badge" :class="neuralTestResult.success ? 'success' : 'error'">
            {{ neuralTestResult.message }}
          </div>

          <div class="setting-row" style="margin-top: 20px;">
            <label class="filter-check">
              <input type="checkbox" v-model="settings.neural_center_embeddings" />
              <span style="font-weight: 500;">Center embeddings on the library average</span>
            </label>
            <small style="display: block; margin-top: 6px; color: var(--text-secondary);">
              Removes the look every video of your library shares, so look-alikes (same set or cast, different scene) score lower
              while real duplicates stay high. Scores change scale (they come out lower): after switching it on, lower the similarity threshold and compare the results.
            </small>
          </div>

          <div class="setting-row" style="margin-top: 20px;">
            <div class="filter-row" style="margin-top: 0; margin-bottom: 8px;">
              <span style="font-weight: 500;">pHash Pre-Filter Gate</span>
            </div>
            <SliderFine v-model="settings.neural_phash_gate" :min="40" :max="99" :step="1" :decimals="0" suffix="%" />
            <small style="display: block; margin-top: 6px; color: var(--text-secondary);">
              Minimum pHash similarity required before running deep neural comparison (default 60%).
            </small>

            <!-- Gate Disclaimers -->
            <div v-if="settings.neural_phash_gate === 0" class="impact-preview warning" style="margin-top: 10px;">
              <span class="impact-icon">⚠️</span>
              <div class="impact-content">
                <strong>Gate Disabled (0%) — Scan Performance Impact</strong>
                <p>All video pairs with matching durations will be evaluated using neural embeddings. Recommended for discovering heavily altered, cropped, or cross-format duplicates (e.g. WMV/AVI/MPEG vs MP4), but comparison time will be significantly higher on large libraries.</p>
              </div>
            </div>

            <div v-else-if="settings.neural_phash_gate < 50" class="impact-preview warning" style="margin-top: 10px;">
              <span class="impact-icon">⚡</span>
              <div class="impact-content">
                <strong>Aggressive Neural Matching ({{ settings.neural_phash_gate }}%)</strong>
                <p>Pairs with low perceptual hash similarity will still proceed to neural vision analysis. This helps catch transcoded, letterboxed, or cross-format duplicates, with moderate impact on comparison phase duration.</p>
              </div>
            </div>

            <div v-else class="impact-preview" style="margin-top: 10px;">
              <span class="impact-icon">ℹ️</span>
              <div class="impact-content">
                <strong>Pre-Filter Disclaimer</strong>
                <p>pHash acts as an early-rejection gate to maximize scan speed. If set high, video pairs with compression artifacts, non-square pixel aspect ratios, or format conversions (e.g. WMV vs MP4) may be dropped before neural comparison evaluates them.</p>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- DB Management -->
    <div class="card mb-3">
      <div class="card-header">Database Management</div>
      <div class="card-body db-mgmt-body" style="padding: 16px">
        <div class="db-mgmt-row">
          <div class="db-info">
            <strong>Cleanup Database</strong>
            <p>Remove records for files that no longer exist on disk.</p>
          </div>
          <button class="bl-del-btn" @click="cleanupDB" :disabled="dbActionLoading">Cleanup</button>
        </div>
        <div class="db-mgmt-row">
          <div class="db-info">
            <strong>Export Database</strong>
            <p>Save a copy of your library connection and metadata.</p>
          </div>
          <button class="bl-del-btn" @click="exportDB" :disabled="dbActionLoading">Export</button>
        </div>
        <div class="db-mgmt-row">
          <div class="db-info">
            <strong>Import Database</strong>
            <p>Overwrite the current database with a backup file.</p>
          </div>
          <button class="bl-del-btn danger" @click="importDB" :disabled="dbActionLoading">Import</button>
        </div>
        <div class="db-mgmt-row">
          <div class="db-info">
            <strong>Reset Database</strong>
            <p>Clear all indexed files and metadata. ⚠️ Irreversible.</p>
          </div>
          <button class="bl-del-btn danger" @click="resetDB" :disabled="dbActionLoading">Reset</button>
        </div>
      </div>
    </div>

    <button class="bl-del-btn danger"
      style="width:100%; margin-top: 10px; margin-bottom: 24px; padding: 12px; font-weight: 600;"
      @click="resetToDefaults">
      Reset Settings to Defaults
    </button>

    <!-- Backend Connection: ONLY SHOW IN DESKTOP (Wails) MODE -->
    <div v-if="isWails" class="card mb-3" style="margin-top: 24px; border-top: 3px solid var(--accent);">
      <div class="card-header">Backend Connection</div>
      <div class="card-body" ref="connBlock">
        <div class="setting-group">
          <div class="connection-toggle-container">
            <button class="conn-toggle" :class="{ active: connectionConfig.mode === 'local' }"
              @click="connectionConfig.mode = 'local'">
              Local Desktop
            </button>
            <button class="conn-toggle" :class="{ active: connectionConfig.mode === 'remote' }"
              @click="connectionConfig.mode = 'remote'">
              Remote Server
            </button>
          </div>

          <div v-if="connectionConfig.mode === 'remote'" class="remote-config-area">
            <label style="display: block; font-size: 13px; margin-bottom: 8px;">Server Address (URL)</label>
            <div style="display: flex; gap: 8px;">
              <input v-model="connectionConfig.url" class="remote-url-input" placeholder="http://192.168.1.10:8080"
                @keyup.enter="saveConnection" />
              <button class="action-btn secondary" style="padding: 0 16px; height: 36px;" @click="testConnection"
                :disabled="testLoading">
                {{ testLoading ? '...' : 'Test' }}
              </button>
            </div>
            <small style="display: block; margin-top: 8px; color: var(--text-secondary);">
              Connecting to a remote host will reload the app. Local filesystem pickers will be restricted to the
              server's path environment.
            </small>
            <div v-if="testResult" class="test-badge" :class="testResult.success ? 'success' : 'error'">
              {{ testResult.message }}
            </div>
          </div>

          <button v-if="connDirty" class="action-btn primary" style="width: 100%; margin-top: 16px;"
            @click="saveConnection">
            Apply & Restart Connection
          </button>
        </div>
      </div>
    </div>

    <!-- Access key for the server API (browser / remote mode) -->
    <div v-if="isRemote" class="card mb-3" style="margin-top: 24px;">
      <div class="card-header">Access Key</div>
      <div class="card-body">
        <div class="setting-group">
          <div style="display: flex; gap: 8px; align-items: center;">
            <input class="remote-url-input" v-model="accessKeyDraft" :type="accessKeyVisible ? 'text' : 'password'"
              :disabled="accessKeyBusy" placeholder="unavailable" @keyup.enter="saveAccessKey" />
            <button class="action-btn secondary" style="padding: 0 16px; height: 36px;" @click="accessKeyVisible = !accessKeyVisible">
              {{ accessKeyVisible ? 'Hide' : 'Show' }}
            </button>
            <button class="action-btn primary" style="padding: 0 16px; height: 36px;" @click="saveAccessKey"
              :disabled="accessKeyBusy || !accessKeyDraft.trim() || accessKeyDraft.trim() === accessKey">
              {{ accessKeyBusy ? '...' : 'Save' }}
            </button>
          </div>
          <div v-if="accessKeyIsDefault" class="test-badge error" style="margin-top: 8px;">
            It's the default key. Change it, bro.
          </div>
          <small v-else style="display: block; margin-top: 8px; color: var(--text-secondary);">
            Every device (browser or desktop app) needs this key. Changing it signs out the others.
          </small>
          <div v-if="accessKeySaved" class="test-badge success" style="margin-top: 8px;">Access key updated.</div>
          <div v-if="accessKeyError" class="test-badge error" style="margin-top: 8px;">{{ accessKeyError }}</div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, onMounted, computed, inject, watch, nextTick } from 'vue'
import { GetSettings, SaveSettings, ResetDB, CleanupDB, ExportDB, ImportDB, ResetSettings, getConnectionConfig, setConnectionConfig, GetDebugInfo, CheckForUpdates, TestNeuralBackend, GetStats, GetLocalNeuralStatus, DownloadLocalNeuralModel, SwitchNeuralModel, StartLocalNeuralServer, StopLocalNeuralServer, GetServerAccessKey, SetServerAccessKey } from '../api'
import NumberInput from './NumberInput.vue'
import SliderFine from './SliderFine.vue'
import DirPicker from './DirPicker.vue'
import PathInput from './PathInput.vue'

const showModal = inject('showModal')

// Determine if we are running in Wails (desktop context)
const isWails = !!window.go

const props = defineProps({ compact: { type: Boolean, default: false } })

const emit = defineEmits(['openSettings', 'results-changed'])
const settings = ref({
  include_list: [],
  black_list: [],
  percent: 96,
  percent_duration_difference: 20,
  filter_by_duration: false, // New virtual switch or added to backend config later
  duration_difference_min_seconds: 0,
  duration_difference_max_seconds: 3600,
  thumbnails: 4,
  concurrency: 4,
  auto_fetch_thumbnails: true,
  filter_by_file_size: false,
  minimum_file_size: 0,
  maximum_file_size: 0,
  cleanup_orphans: false,
  neural_backend_enabled: false,
  neural_backend_url: 'http://127.0.0.1:8765',
  neural_model: 'clip-vit-b32',
  neural_phash_gate: 60,
  neural_center_embeddings: false,
  local_neural_engine: false,
  local_neural_lan_server: false,
  local_neural_port: 8765
})

const baseSettings = ref(null)
const dbStats = ref(null)
const saveSuccess = ref(false)
const dbActionLoading = ref(false)

const localNeuralStatus = ref({ supported: false, model_downloaded: false, downloaded_models: {}, models: [], db_neural_model: 'clip-vit-b32', db_embedding_count: 0, server_running: false, local_ips: [] })
const downloadingModel = ref(false)
const downloadProgress = ref({ percent: 0, status: '' })
const copiedUrl = ref('')
const modelSwitching = ref(false)
const clearEmbeddingsOnSwitch = ref(false)

const fallbackModels = {
  'clip-vit-b32': { id: 'clip-vit-b32', name: 'CLIP ViT-B/32', approx_size_mb: 155 },
  'dinov2-vits14': { id: 'dinov2-vits14', name: 'DINOv2-Small (vits14)', approx_size_mb: 45 },
}

const selectedModelId = computed(() => settings.value.neural_model || 'clip-vit-b32')

const selectedModelSpec = computed(() => {
  const list = localNeuralStatus.value.models || []
  const found = list.find(m => m.id === selectedModelId.value)
  return found || fallbackModels[selectedModelId.value] || fallbackModels['clip-vit-b32']
})

const selectedModelDownloaded = computed(() => {
  const map = localNeuralStatus.value.downloaded_models
  if (map && typeof map[selectedModelId.value] === 'boolean') {
    return map[selectedModelId.value]
  }
  return !!localNeuralStatus.value.model_downloaded
})

const switchModelNow = async () => {
  modelSwitching.value = true
  try {
    await SwitchNeuralModel(selectedModelId.value, clearEmbeddingsOnSwitch.value)
    await loadLocalNeuralStatus()
    if (baseSettings.value) {
      baseSettings.value.neural_model = selectedModelId.value
    }
    if (settings.value.neural_backend_enabled && settings.value.neural_backend_url) {
      await testNeuralBackendConnection()
    }
    emit('results-changed')
  } catch (e) {
    alert(`Failed to switch model: ${e.message}`)
  } finally {
    modelSwitching.value = false
  }
}

const pickerVisible = ref(false)
const pickerType = ref('include') // 'include' or 'exclude'
const pickerTargetIndex = ref(-1)
const pickerTargetValue = ref('/')

const connectionConfig = ref(getConnectionConfig())
const baseConnConfigStr = ref(JSON.stringify(connectionConfig.value))
const connBlock = ref(null)

// In remote mode the VDFusion backend runs on another machine, so
// "Use Apple Silicon Neural Engine for this Mac" is meaningless —
// 127.0.0.1 would resolve on the remote server, not on this Mac.
// LAN sharing is still useful: it lets the remote server call back
// to this Mac's CoreML engine over the network.
const isRemote = computed(() => connectionConfig.value.mode === 'remote')

const accessKey = ref('')
const accessKeyDraft = ref('')
const accessKeyIsDefault = ref(false)
const accessKeyVisible = ref(false)
const accessKeyBusy = ref(false)
const accessKeySaved = ref(false)
const accessKeyError = ref('')

async function loadAccessKey() {
  try {
    const info = await GetServerAccessKey()
    accessKey.value = info.key
    accessKeyDraft.value = info.key
    accessKeyIsDefault.value = info.is_default
    accessKeyError.value = ''
  } catch (e) {
    accessKey.value = ''
    accessKeyDraft.value = ''
    accessKeyError.value = String(e.message || e)
  }
}

async function saveAccessKey() {
  const next = accessKeyDraft.value.trim()
  if (!next || next === accessKey.value) return
  accessKeyBusy.value = true
  accessKeySaved.value = false
  accessKeyError.value = ''
  try {
    const info = await SetServerAccessKey(next)
    accessKey.value = info.key
    accessKeyDraft.value = info.key
    accessKeyIsDefault.value = info.is_default
    accessKeySaved.value = true
  } catch (e) {
    accessKeyError.value = String(e.message || e)
  } finally {
    accessKeyBusy.value = false
  }
}

onMounted(() => {
  if (isRemote.value) loadAccessKey()
})

const isMacLanUrl = computed(() => {
  if (!settings.value.neural_backend_url) return false
  const ips = localNeuralStatus.value.local_ips || []
  return ips.some(ip => settings.value.neural_backend_url.includes(ip))
})

watch(() => connectionConfig.value.mode, async (newMode) => {
  if (newMode === 'remote') {
    await nextTick()
    if (connBlock.value) {
      connBlock.value.scrollIntoView({ behavior: 'smooth', block: 'center' })
    }
  }
})

const testLoading = ref(false)
const testResult = ref(null)
const versionInfo = ref(null)
const updateLoading = ref(false)
const updateAvailable = ref(null)

const neuralTestLoading = ref(false)
const neuralTestResult = ref(null)

const testNeuralBackendConnection = async () => {
  if (!settings.value.neural_backend_url) {
    neuralTestResult.value = { success: false, message: 'Please enter a server URL first' }
    return
  }
  neuralTestLoading.value = true
  neuralTestResult.value = null
  try {
    const res = await TestNeuralBackend(settings.value.neural_backend_url)
    if (res && res.status === 'ok') {
      const modelName = res.model || 'CLIP ViT-B/32'
      const providers = res.providers ? ` (${res.providers.join(', ')})` : ''
      neuralTestResult.value = { success: true, message: `Connected! Running ${modelName}${providers}` }
    } else {
      neuralTestResult.value = { success: false, message: 'Unexpected response from backend' }
    }
  } catch (e) {
    neuralTestResult.value = { success: false, message: `Connection failed: ${e.message}` }
  } finally {
    neuralTestLoading.value = false
  }
}

const loadLocalNeuralStatus = async () => {
  try {
    const st = await GetLocalNeuralStatus()
    if (st) {
      localNeuralStatus.value = st
      if (st.download_progress?.active) {
        downloadingModel.value = true
        downloadProgress.value = st.download_progress
      }
    }
  } catch (e) { }
}

const startModelDownload = async () => {
  downloadingModel.value = true
  downloadProgress.value = { percent: 0, status: 'Starting download...' }
  try {
    await DownloadLocalNeuralModel(selectedModelId.value)
    const interval = setInterval(async () => {
      const st = await GetLocalNeuralStatus()
      if (st?.download_progress) {
        downloadProgress.value = st.download_progress
        if (!st.download_progress.active) {
          clearInterval(interval)
          downloadingModel.value = false
          await loadLocalNeuralStatus()
          if (localNeuralStatus.value.server_running && (settings.value.local_neural_engine || settings.value.local_neural_lan_server)) {
            try {
              await SaveSettings(settings.value)
              await StartLocalNeuralServer(!!settings.value.local_neural_lan_server, settings.value.local_neural_port || 8765, selectedModelId.value)
              if (baseSettings.value) baseSettings.value.neural_model = selectedModelId.value
            } catch (e) {}
          }
          if (neuralTestResult.value && settings.value.neural_backend_url) {
            await testNeuralBackendConnection()
          }
        }
      }
    }, 1000)
  } catch (e) {
    downloadingModel.value = false
    alert(`Download failed: ${e.message}`)
  }
}

const onToggleLocalNeural = () => {
  if (settings.value.local_neural_engine && !isRemote.value) {
    settings.value.neural_backend_enabled = true
    settings.value.neural_backend_url = `http://127.0.0.1:${settings.value.local_neural_port || 8765}`
  }
}

const copyLanUrl = (ip) => {
  const url = `http://${ip}:${settings.value.local_neural_port || 8765}`
  navigator.clipboard.writeText(url)
  copiedUrl.value = url
  setTimeout(() => { copiedUrl.value = '' }, 2000)
}

const onToggleLanServer = async () => {
  try {
    if (settings.value.local_neural_lan_server) {
      await StartLocalNeuralServer(true, settings.value.local_neural_port || 8765)
    } else {
      if (!settings.value.local_neural_engine) {
        await StopLocalNeuralServer()
      }
    }
    await loadLocalNeuralStatus()
  } catch (e) {
    console.error('Failed to toggle LAN server', e)
  }
}

const useLanUrlAsBackend = async (ip) => {
  const url = `http://${ip}:${settings.value.local_neural_port || 8765}`
  settings.value.neural_backend_enabled = true
  settings.value.neural_backend_url = url
  await testNeuralBackendConnection()
}

const checkUpdates = async () => {
  updateLoading.value = true
  try {
    const res = await CheckForUpdates()
    versionInfo.value = res
    if (res.update_available) {
      updateAvailable.value = res
    } else {
      updateAvailable.value = null
      showModal({ title: 'Up to Date', message: 'You are running the latest version.', type: 'alert' })
    }
  } catch (e) {
    console.error('Failed to check updates', e)
  } finally {
    updateLoading.value = false
  }
}

const connDirty = computed(() => {
  return JSON.stringify(connectionConfig.value) !== baseConnConfigStr.value
})

const testConnection = async () => {
  if (!connectionConfig.value.url) {
    testResult.value = { success: false, message: 'Please enter a server URL first' }
    return
  }
  testLoading.value = true
  testResult.value = null
  try {
    // Override fetch to test against prospective URL
    const originalBase = localStorage.getItem('vdf_connection_config');
    localStorage.setItem('vdf_connection_config', JSON.stringify(connectionConfig.value));

    // We can't easily re-init the whole API module without a reload,
    // but GetDebugInfo already respects the dynamic base
    const info = await GetDebugInfo(connectionConfig.value.url)
    testResult.value = { success: true, message: `Success! Connected to version ${info.version || 'unknown'}` }

    // Restore
    if (originalBase) localStorage.setItem('vdf_connection_config', originalBase);
    else localStorage.removeItem('vdf_connection_config');
  } catch (e) {
    testResult.value = { success: false, message: `Failed: ${e.message}` }
  } finally {
    testLoading.value = false
  }
}

const saveConnection = () => {
  setConnectionConfig(connectionConfig.value)
}

const isDirty = computed(() => {
  if (!baseSettings.value) return false
  return JSON.stringify(settings.value) !== JSON.stringify(baseSettings.value)
})

const scanImpact = computed(() => {
  if (!baseSettings.value || settings.value.thumbnails === baseSettings.value.thumbnails) return null

  const oldVal = baseSettings.value.thumbnails
  const newVal = settings.value.thumbnails
  const totalFiles = dbStats.value?.total_files ?? 0
  const maxInDb = dbStats.value?.max_thumbnails ?? 0

  if (totalFiles > 0 && maxInDb > 0) {
    if (newVal > maxInDb) {
      return {
        level: 'upgrade',
        icon: '⚡',
        title: 'Partial Rescan (Incremental)',
        message: `Only ${newVal - maxInDb} new frame(s) will be extracted per file. Existing ${maxInDb} hashes will be reused. UI will be capped at 7 frames.`
      }
    } else {
      return {
        level: 'recalc',
        icon: '✨',
        title: 'Instant Recalculation',
        message: `No new extraction needed. Will instantly reuse the first ${newVal} existing hashes.`
      }
    }
  }

  // If DB has no indexed files yet, there are no existing hashes to recalculate or partially rescan
  if (totalFiles === 0 && dbStats.value !== null) {
    return null
  }

  if (newVal > oldVal) {
    return {
      level: 'upgrade',
      icon: '⚡',
      title: 'Partial Rescan (Incremental)',
      message: `Only ${newVal - oldVal} new frame(s) will be extracted per file. Existing ${oldVal} hashes will be reused. UI will be capped at 7 frames.`
    }
  } else {
    return {
      level: 'recalc',
      icon: '✨',
      title: 'Instant Recalculation',
      message: `No new extraction needed. Will instantly reuse the first ${newVal} existing hashes.`
    }
  }
})

const minSizeMB = computed({
  get: () => Math.round(settings.value.minimum_file_size / (1024 * 1024)),
  set: (val) => { settings.value.minimum_file_size = val * 1024 * 1024 }
})

const maxSizeMB = computed({
  get: () => Math.round(settings.value.maximum_file_size / (1024 * 1024)),
  set: (val) => { settings.value.maximum_file_size = val * 1024 * 1024 }
})

const newInc = ref('')
const newBL = ref('')

onMounted(async () => {
  refresh()
  loadLocalNeuralStatus()
  if (window.runtime?.EventsOn) {
    window.runtime.EventsOn('neural_download_progress', (p) => {
      downloadProgress.value = p
      if (p.percent >= 100 || p.status === 'Ready') {
        downloadingModel.value = false
        loadLocalNeuralStatus()
      }
    })
  }
  try {
    const info = await GetDebugInfo()
    versionInfo.value = { current: info.version }
  } catch (e) { }
})

const refresh = async () => {
  try {
    const [s, stats] = await Promise.all([
      GetSettings(),
      GetStats().catch(() => null)
    ])
    if (s) {
      if (s.neural_phash_gate === undefined) s.neural_phash_gate = 60
      if (s.neural_center_embeddings === undefined) s.neural_center_embeddings = false
      if (!s.neural_model) s.neural_model = 'clip-vit-b32'
      if (isRemote.value) {
        s.local_neural_engine = false
      }
      settings.value = s
      baseSettings.value = JSON.parse(JSON.stringify(s))
    }
    if (stats) {
      dbStats.value = stats
    }
  } catch (e) { console.error('Error loading settings', e) }
}

const addPath = (type) => {
  const list = type === 'include' ? 'include_list' : 'black_list'
  if (!settings.value[list]) settings.value[list] = []
  settings.value[list].push('')
}

const removePath = (type, i) => {
  const list = type === 'include' ? 'include_list' : 'black_list'
  settings.value[list].splice(i, 1)
}

const openPicker = (type, index) => {
  const list = type === 'include' ? 'include_list' : 'black_list'
  pickerType.value = type
  pickerTargetIndex.value = index
  pickerTargetValue.value = settings.value[list][index] || '/'
  pickerVisible.value = true
}

const onDirSelected = (path) => {
  if (pickerTargetIndex.value !== -1) {
    const list = pickerType.value === 'include' ? 'include_list' : 'black_list'
    settings.value[list][pickerTargetIndex.value] = path
  }
  pickerVisible.value = false
}

const save = async () => {
  try {
    await SaveSettings(settings.value)

    // Sync local neural server AFTER SaveSettings so it picks up the newly saved neural_model
    try {
      if (settings.value.local_neural_lan_server || settings.value.local_neural_engine) {
        await StartLocalNeuralServer(!!settings.value.local_neural_lan_server, settings.value.local_neural_port || 8765, selectedModelId.value)
      } else {
        await StopLocalNeuralServer()
      }
    } catch (e) {}

    baseSettings.value = JSON.parse(JSON.stringify(settings.value))
    saveSuccess.value = true
    loadLocalNeuralStatus()
    if (neuralTestResult.value && settings.value.neural_backend_url) {
      testNeuralBackendConnection()
    }
    GetStats().then(stats => { if (stats) dbStats.value = stats }).catch(() => {})
    setTimeout(() => {
      saveSuccess.value = false
    }, 2000)
  } catch (e) {
    showModal({ title: 'Save Failed', message: 'Error saving settings: ' + e.message, type: 'alert' })
  }
}

const resetToDefaults = async () => {
  const confirmed = await showModal({
    title: 'Reset Settings',
    message: 'Reset ALL settings to their default values? Your search directories and blacklist will be preserved, but thresholds and other options will be reset.',
    confirmLabel: 'Reset to Defaults',
    isDanger: true
  })

  if (confirmed) {
    try {
      await ResetSettings()
      await refresh()
      showModal({ title: 'Settings Reset', message: 'Settings have been restored to defaults.', type: 'alert' })
    } catch (e) {
      showModal({ title: 'Reset Failed', message: String(e), type: 'alert' })
    }
  }
}

const resetDB = async () => {
  const confirmed = await showModal({
    title: 'Reset Database',
    message: 'Are you sure you want to RESET the database? This will clear all indexed data and metadata. This action is irreversible!',
    confirmLabel: 'Reset Everything',
    isDanger: true
  })

  if (confirmed) {
    dbActionLoading.value = true
    try {
      await ResetDB()
      await refresh()
      emit('results-changed')
      showModal({ title: 'Reset Successful', message: 'Database has been cleared.', type: 'alert' })
    } catch (e) {
      showModal({ title: 'Reset Failed', message: String(e), type: 'alert' })
    }
    dbActionLoading.value = false
  }
}

const cleanupDB = async () => {
  dbActionLoading.value = true
  try {
    const res = await CleanupDB()
    await refresh()
    emit('results-changed')
    showModal({
      title: 'Cleanup Complete',
      message: `${res.removed_count} orphaned entries removed from the database.`,
      type: 'alert'
    })
  } catch (e) {
    showModal({ title: 'Cleanup Failed', message: String(e), type: 'alert' })
  }
  dbActionLoading.value = false
}

const exportDB = async () => {
  dbActionLoading.value = true
  try {
    await ExportDB()
  } catch (e) {
    showModal({ title: 'Export Failed', message: String(e), type: 'alert' })
  }
  dbActionLoading.value = false
}

const importDB = async () => {
  const confirmed = await showModal({
    title: 'Import Database',
    message: 'WARNING: Importing a database will replace your current library completely! Any unsaved configurations or currently scanning tasks will be interrupted. Continue?',
    confirmLabel: 'Overwrite Database',
    isDanger: true
  })

  if (confirmed) {
    dbActionLoading.value = true
    try {
      await ImportDB()
      showModal({ title: 'Import Successful', message: 'The database has been updated.', type: 'alert' })
      emit('results-changed') // Trigger a reload at the app level
      setTimeout(() => window.location.reload(), 1500) // Easiest way to fully reinstate the state
    } catch (e) {
      showModal({ title: 'Import Failed', message: String(e), type: 'alert' })
    }
    dbActionLoading.value = false
  }
}

defineExpose({ refresh })
</script>

<style scoped>
.path-chip.bl {
  border-color: #fee2e2;
  background: #fef2f2;
}

.save-btn.success,
.manage-bl-btn.success {
  background: var(--success) !important;
  border-color: var(--success) !important;
  color: white !important;
}

.db-mgmt-body {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.db-mgmt-row {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding-bottom: 12px;
  border-bottom: 1px solid var(--border);
}

.db-mgmt-row:last-child {
  border-bottom: none;
  padding-bottom: 0;
}

.db-info strong {
  display: block;
  font-size: 14px;
}

.db-info p {
  margin: 0;
  font-size: 12px;
  color: var(--text-muted);
}

.bl-del-btn {
  background: none;
  border: 1px solid var(--border);
  border-radius: var(--radius-xs);
  cursor: pointer;
  padding: 6px 14px;
  font-size: 12px;
  color: var(--text);
  transition: all 0.15s ease;
}

.bl-del-btn:hover {
  background: var(--surface-alt);
}

.bl-del-btn.danger {
  color: var(--danger);
  border-color: var(--danger);
}

.bl-del-btn.danger:hover {
  background: rgba(239, 68, 68, 0.1);
}

.path-row {
  display: flex;
  gap: 8px;
  margin-bottom: 8px;
  align-items: center;
}

.path-row input {
  flex: 1;
  background: var(--background);
  border: 1px solid var(--border);
  border-radius: var(--radius-xs);
  padding: 6px 12px;
  color: var(--text);
  font-family: inherit;
  font-size: 13px;
}

.icon-btn {
  background: var(--surface-alt);
  border: 1px solid var(--border);
  border-radius: var(--radius-xs);
  cursor: pointer;
  padding: 4px 10px;
  font-size: 14px;
  color: var(--text);
  transition: all 0.15s ease;
  display: flex;
  align-items: center;
  justify-content: center;
  height: 32px;
  width: 32px;
}

.icon-btn:hover {
  border-color: var(--text-muted);
  background: var(--surface);
}

.icon-btn.danger:hover {
  border-color: var(--danger);
  color: var(--danger);
  background: rgba(239, 68, 68, 0.1);
}

.btn-small {
  padding: 4px 12px;
  font-size: 12px;
}

.impact-preview {
  margin-top: 10px;
  padding: 10px 14px;
  border-radius: var(--radius-sm);
  display: flex;
  gap: 12px;
  align-items: flex-start;
  border: 1px solid transparent;
  animation: slideDown 0.2s ease-out;
}

.impact-preview.upgrade {
  background: rgba(var(--accent-rgb, 99, 102, 241), 0.08);
  border-color: rgba(var(--accent-rgb, 99, 102, 241), 0.2);
}

.impact-preview.recalc {
  background: rgba(34, 197, 94, 0.08);
  border-color: rgba(34, 197, 94, 0.2);
}

.impact-preview.warning {
  background: rgba(245, 158, 11, 0.08);
  border-color: rgba(245, 158, 11, 0.2);
}

.impact-preview.danger {
  background: rgba(239, 68, 68, 0.08);
  border-color: rgba(239, 68, 68, 0.2);
}

.impact-icon {
  font-size: 18px;
}

.impact-content strong {
  display: block;
  font-size: 13px;
  margin-bottom: 2px;
}

.impact-preview.upgrade strong {
  color: var(--accent);
}

.impact-preview.recalc strong {
  color: var(--success);
}

.impact-preview.warning strong {
  color: var(--warning);
}

.impact-preview.danger strong {
  color: var(--danger);
}

.impact-content p {
  margin: 0;
  font-size: 11px;
  color: var(--text-secondary);
  line-height: 1.4;
}

@keyframes slideDown {
  from {
    opacity: 0;
    transform: translateY(-5px);
  }

  to {
    opacity: 1;
    transform: translateY(0);
  }
}

.display-toggles {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 8px;
  background: var(--surface-alt);
  border-radius: var(--radius-xs);
  border: 1px solid var(--border);
}

.filter-check {
  display: flex;
  align-items: center;
  gap: 10px;
  font-size: 13px;
  cursor: pointer;
}

.filter-check input {
  width: 16px;
  height: 16px;
  cursor: pointer;
}

/* Connection Settings Styles */
.connection-toggle-container {
  display: flex;
  gap: 4px;
  background: var(--bg);
  padding: 4px;
  border-radius: 10px;
  border: 1px solid var(--border);
  margin-bottom: 20px;
}

.conn-toggle {
  flex: 1;
  padding: 10px;
  border: 1px solid transparent;
  background: transparent;
  color: var(--text-secondary);
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
  border-radius: 8px;
  transition: all 0.2s;
}

.conn-toggle:hover:not(.active) {
  background: var(--surface-alt);
  color: var(--text);
}

.conn-toggle.active {
  background: var(--surface);
  color: var(--accent);
  border-color: var(--border);
  box-shadow: var(--shadow);
}

.remote-config-area {
  padding: 16px;
  background: var(--surface-alt);
  border-radius: 12px;
  border: 1px dashed var(--border);
}

.remote-url-input {
  flex: 1;
  height: 36px;
  background: var(--background);
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 0 12px;
  color: var(--text);
  font-family: inherit;
  font-size: 13px;
}

.test-badge {
  margin-top: 12px;
  padding: 8px 12px;
  border-radius: 6px;
  font-size: 12px;
  font-weight: 500;
}

.test-badge.success {
  background: rgba(16, 185, 129, 0.1);
  color: #10b981;
  border: 1px solid rgba(16, 185, 129, 0.2);
}

.test-badge.error {
  background: rgba(239, 68, 68, 0.1);
  color: var(--danger);
  border: 1px solid rgba(239, 68, 68, 0.2);
}
</style>
