import * as WailsApp from '../wailsjs/go/main/App';
import { EventsOn as WailsEventsOn } from '../wailsjs/runtime/runtime';
import { config, db, engine, main } from '../wailsjs/go/models';

declare global {
    interface Window {
        go: any;
        runtime: any;
    }
}

import { getDatabase, syncSession } from './db';

const isWailsApp = !!window.go;

export interface ConnectionConfig {
    mode: 'local' | 'remote';
    url: string;
}

export function getConnectionConfig(): ConnectionConfig {
    if (typeof localStorage !== 'undefined') {
        const saved = localStorage.getItem('vdf_connection_config');
        if (saved) {
            try {
                return JSON.parse(saved);
            } catch (e) {
                console.error('Failed to parse connection config', e);
            }
        }
    }
    const hostUrl = typeof window !== 'undefined' && window.location?.host ? `${window.location.protocol}//${window.location.host}` : '';
    return { mode: isWailsApp ? 'local' : 'remote', url: isWailsApp ? '' : hostUrl };
}

export function setConnectionConfig(config: ConnectionConfig) {
    if (typeof localStorage !== 'undefined') {
        localStorage.setItem('vdf_connection_config', JSON.stringify(config));
    }
    if (typeof window !== 'undefined' && window.location?.reload) {
        window.location.reload(); // Re-initialize everything
    }
}

const connConfig = getConnectionConfig();
const isWails = connConfig.mode === 'local' && isWailsApp;

function normalizeUrl(url: string) {
    if (!url) return "";
    let normalized = url.trim();
    if (!/^https?:\/\//i.test(normalized)) {
        normalized = `http://${normalized}`;
    }
    return normalized.replace(/\/$/, '');
}

const apiBase = connConfig.mode === 'remote' ? normalizeUrl(connConfig.url) : "";
const remoteProxyCache = new Map<string, Promise<string>>();
const resolvedProxyBase = new Map<string, string>();

async function resolveRemoteBase(targetUrl: string): Promise<string> {
    if (!targetUrl || !isWailsApp || !window.go?.main?.App?.StartRemoteProxy) {
        return targetUrl;
    }
    const existing = resolvedProxyBase.get(targetUrl);
    if (existing) return existing;

    let pending = remoteProxyCache.get(targetUrl);
    if (!pending) {
        pending = window.go.main.App.StartRemoteProxy(targetUrl)
            .then((proxied: string) => {
                resolvedProxyBase.set(targetUrl, proxied);
                return proxied;
            })
            .catch((err: any) => {
                remoteProxyCache.delete(targetUrl);
                throw err;
            });
        remoteProxyCache.set(targetUrl, pending);
    }
    return pending;
}

const ACCESS_KEY_STORAGE = 'vdf_access_key';

export function getAccessKey(): string {
    try {
        return localStorage.getItem(ACCESS_KEY_STORAGE) || '';
    } catch {
        return '';
    }
}

export function setAccessKey(key: string) {
    try {
        localStorage.setItem(ACCESS_KEY_STORAGE, key.trim());
    } catch {
        /* storage unavailable: key is only kept for this page load */
    }
    sessionAccessKey = key.trim();
}

let sessionAccessKey = '';

function currentAccessKey(): string {
    return sessionAccessKey || getAccessKey();
}

async function authedFetch(url: string, init: RequestInit = {}): Promise<Response> {
    let targetUrl = url;
    if (apiBase && targetUrl.startsWith(apiBase)) {
        const effectiveBase = await resolveRemoteBase(apiBase);
        targetUrl = effectiveBase + targetUrl.slice(apiBase.length);
    }
    const send = (key: string) => {
        const headers = new Headers(init.headers);
        if (key) headers.set('Authorization', `Bearer ${key}`);
        return fetch(targetUrl, { ...init, headers });
    };
    let res = await send(currentAccessKey());
    if (res.status === 401 && !isWails) {
        // Wait for the in-app key gate; it cannot be dismissed, only satisfied.
        res = await send(await requestAccessKey());
    }
    if (!res.ok) throw await failureFor(res);
    return res;
}

async function failureFor(res: Response): Promise<Error> {
    let message = `Request failed (${res.status})`;
    try {
        const body = await res.json();
        if (body?.error) message = body.error;
    } catch {
        /* non-JSON error body: keep the status message */
    }
    return new Error(message);
}

type GateListener = (visible: boolean) => void;
let gateListener: GateListener | null = null;
let gateWaiters: Array<(key: string) => void> = [];
let gateVisible = false;
// Set once the WebSocket logic exists: reconnect right away when a key has just been accepted.
let wsReconnectNow: (() => void) | null = null;

function requestAccessKey(): Promise<string> {
    return new Promise(resolve => {
        gateWaiters.push(resolve);
        gateVisible = true;
        gateListener?.(true);
    });
}

export function onAccessKeyRequired(listener: GateListener): () => void {
    gateListener = listener;
    if (gateVisible) listener(true);
    return () => {
        if (gateListener === listener) gateListener = null;
    };
}

export type KeyCheck = 'ok' | 'wrong' | 'blocked' | 'unreachable';

export async function verifyAccessKey(key: string): Promise<KeyCheck> {
    try {
        const effectiveBase = await resolveRemoteBase(apiBase);
        const res = await fetch(`${effectiveBase}/api/auth/verify`, { headers: { Authorization: `Bearer ${key.trim()}` } });
        if (res.ok) return 'ok';
        if (res.status === 429) return 'blocked';
        return 'wrong';
    } catch {
        return 'unreachable';
    }
}

// Called by the gate once a key has been verified: stores it and releases every request waiting on it.
export function submitAccessKey(key: string) {
    const trimmed = key.trim();
    setAccessKey(trimmed);
    gateVisible = false;
    gateListener?.(false);
    const waiters = gateWaiters;
    gateWaiters = [];
    waiters.forEach(resolve => resolve(trimmed));
    wsReconnectNow?.();
}

// Initialization is lazy via ensureSessionSynced()
let sessionSyncPromise: Promise<void> | null = null;
async function ensureSessionSynced() {
    if (sessionSyncPromise) return sessionSyncPromise;
    sessionSyncPromise = (async () => {
        try {
            if (!isWails && !apiBase) {
                console.log('RxDB: API not ready, skipping session sync');
                return;
            }
            const dbInfo = await GetDebugInfo();
            const instId = dbInfo.instance_id || 'default';
            const sessionKey = dbInfo.boot_id ? `${instId}:${dbInfo.boot_id}` : instId;
            console.log(`RxDB: Starting session sync for ${sessionKey}`);
            await syncSession(sessionKey);
        } catch (e) {
            console.error('RxDB: Failed to sync session', e);
            sessionSyncPromise = null; // Allow retry
        }
    })();
    return sessionSyncPromise;
}

async function generateLogId(type: string, data: any): Promise<string> {
    const content = type + JSON.stringify(data);
    const msgUint8 = new TextEncoder().encode(content);
    const hashBuffer = await crypto.subtle.digest('SHA-256', msgUint8);
    const hashArray = Array.from(new Uint8Array(hashBuffer));
    const hashHex = hashArray.map(b => b.toString(16).padStart(2, '0')).join('');
    return `${type.startsWith('app') ? 'app' : 'sys'}_${hashHex}`;
}

export function GetStreamUrl(path: string): string {
    const key = currentAccessKey();
    const keyParam = key ? `&key=${encodeURIComponent(key)}` : '';
    const base = resolvedProxyBase.get(apiBase) || apiBase;
    return `${base}/api/files/stream?path=${encodeURIComponent(path)}${keyParam}`;
}

async function saveLog(type: string, data: any) {
    try {
        await ensureSessionSynced();
        const db = await getDatabase();
        if (type === 'app_log') {
            await db.activity_logs.upsert({
                id: await generateLogId('app_log', data),
                time: data.time || new Date().toLocaleTimeString(),
                severity: data.severity || 'info',
                message: data.message
            });
            return true;
        } else if (type === 'system_log') {
            const line = typeof data === 'string' ? data : data.line;
            const l = line.toLowerCase();

            const isHttp = /"(GET|POST|PUT|DELETE|PATCH) .* HTTP\/[12]\.\d"/.test(line);
            const isNonCritical = /\s([1-4]\d\d)\s/.test(line) || line.includes('- 404');
            const isError = l.includes('error') || l.includes('failed') || l.includes('panic') || l.includes(' 50');

            if (isHttp && (isNonCritical || l.includes('favicon.ico')) && !isError) {
                return false;
            }

            if (l.includes('broken pipe') || l.includes('ws write error')) {
                return false;
            }

            await db.system_logs.upsert({
                id: await generateLogId('system_log', line),
                time: new Date().toLocaleTimeString(),
                line: line
            });
            return true;
        }
    } catch (e) {
        console.error('RxDB: Failed to save log', e);
    }
    return true;
}

const eventCallbacks: Record<string, Function[]> = {};
let ws: WebSocket | null = null;
let reconnectTimer: any = null;

function getWsUrl(config: any) {
    const remoteUrl = config.mode === 'remote' ? normalizeUrl(config.url) : `${window.location.protocol}//${window.location.host}`;
    if (!remoteUrl || remoteUrl === 'http://') return null;
    const key = currentAccessKey();
    const keyParam = key ? `?key=${encodeURIComponent(key)}` : '';
    return remoteUrl.replace(/^http/, 'ws') + '/ws' + keyParam;
}

if (!isWails) {
    let lastMsgTime = Date.now();

    const connectWS = async () => {
        const wsUrl = getWsUrl(connConfig);
        if (!wsUrl || wsUrl === '/ws') return;
        if (gateVisible) {
            // The key prompt is open: a handshake without a key can only be refused.
            if (reconnectTimer) clearTimeout(reconnectTimer);
            reconnectTimer = setTimeout(connectWS, 3000);
            return;
        }
        let effectiveWsUrl = wsUrl;
        if (connConfig.mode === 'remote' && apiBase) {
            try {
                const effectiveBase = await resolveRemoteBase(apiBase);
                const key = currentAccessKey();
                const keyParam = key ? `?key=${encodeURIComponent(key)}` : '';
                effectiveWsUrl = effectiveBase.replace(/^http/, 'ws') + '/ws' + keyParam;
            } catch (e) {
                console.error("Failed to start remote proxy for WS", e);
                if (reconnectTimer) clearTimeout(reconnectTimer);
                reconnectTimer = setTimeout(connectWS, 3000);
                return;
            }
        }
        try {
            if (ws) {
                try {
                    ws.onclose = null;
                    ws.onerror = null;
                    ws.onmessage = null;
                    ws.close();
                } catch (_) {}
            }
            ws = new WebSocket(effectiveWsUrl);
            ws.onopen = () => {
                lastMsgTime = Date.now();
            };
            ws.onmessage = (event) => {
                lastMsgTime = Date.now();
                const data = JSON.parse(event.data);
                if (data.type === "progress" && eventCallbacks["scan_progress"]) {
                    eventCallbacks["scan_progress"].forEach(cb => cb(data));
                }
                if (data.type === "results_updated" && eventCallbacks["results_updated"]) {
                    eventCallbacks["results_updated"].forEach(cb => cb(data));
                }
                if (data.type === "app_log") {
                    saveLog('app_log', data);
                    if (eventCallbacks["app_log"]) {
                        eventCallbacks["app_log"].forEach(cb => cb(data));
                    }
                }
                if (data.type === "system_log") {
                    saveLog('system_log', data.line).then(shouldForward => {
                        if (shouldForward && eventCallbacks["system_log"]) {
                            eventCallbacks["system_log"].forEach(cb => cb(data.line));
                        }
                    });
                }
            };
            ws.onclose = () => {
                console.log("WS closed, retrying...");
                if (reconnectTimer) clearTimeout(reconnectTimer);
                // Without a key the server will keep refusing, so do not hammer it.
                reconnectTimer = setTimeout(connectWS, currentAccessKey() ? 2000 : 15000);
            };
            ws.onerror = (e) => {
                console.error("WS error", e);
            };
        } catch (e) {
            console.error("Failed to connect WS", e);
        }
    };
    wsReconnectNow = () => {
        if (reconnectTimer) clearTimeout(reconnectTimer);
        connectWS();
    };
    connectWS();

    // Recover from Mac sleep / lid close / zombie TCP sockets
    const checkConnection = () => {
        if (!ws || ws.readyState !== WebSocket.OPEN) {
            connectWS();
            return;
        }
        // If the socket appeared open but hasn't received anything in >15s, ping or reconnect
        if (Date.now() - lastMsgTime > 15000) {
            try {
                // Sending ping/heartbeat text frame to test if TCP socket is alive
                ws.send("ping");
            } catch (_) {
                connectWS();
            }
        }
    };

    if (typeof window !== 'undefined') {
        window.addEventListener('focus', checkConnection);
        window.addEventListener('online', checkConnection);
        if (typeof document !== 'undefined') {
            document.addEventListener('visibilitychange', () => {
                if (document.visibilityState === 'visible') {
                    checkConnection();
                }
            });
        }
        // Periodic keepalive / zombie detector
        setInterval(checkConnection, 6000);
    }
}
else {
    // Wails mode: Global listeners for persistence (Guarded against HMR duplicates)
    if (!(window as any)._v_vdf_listeners_init) {
        WailsEventsOn('app_log', (data) => {
            saveLog('app_log', data);
        });
        WailsEventsOn('system_log', (data) => {
            saveLog('system_log', data);
        });
        (window as any)._v_vdf_listeners_init = true;
        console.log('RxDB: Global persistence listeners initialized');
    }
}

export async function GetActivityHistory(): Promise<any[]> {
    await ensureSessionSynced();
    const db = await getDatabase();
    const docs = await db.activity_logs.find({
        sort: [{ time: 'asc' }]
    }).exec();
    return docs.map(d => ({
        time: d.time,
        severity: d.severity,
        message: d.message
    }));
}

export async function GetSystemHistory(): Promise<string[]> {
    await ensureSessionSynced();
    const db = await getDatabase();
    const docs = await db.system_logs.find({
        sort: [{ time: 'asc' }]
    }).exec();
    return docs.map(d => d.line);
}


export async function ClearPersistedLogs(): Promise<void> {
    const db = await getDatabase();
    await db.activity_logs.find().remove();
    await db.system_logs.find().remove();
}

export async function StartScan(paths: string[]): Promise<void> {
    if (isWails) return WailsApp.StartScan(paths);
    await authedFetch(`${apiBase}/api/scan/start`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ paths })
    }).then(r => r.json());
}

export async function StopScan(): Promise<void> {
    if (isWails) return WailsApp.StopScan();
    await authedFetch(`${apiBase}/api/scan/stop`, { method: 'POST' }).then(r => r.json());
}

export interface ScanStatus {
    running: boolean;
    stopping?: boolean;
    current: number;
    total: number;
    phase: string;
    last_file: string;
    duration_seconds: number;
    eta_seconds?: number;
}

export async function GetScanStatus(): Promise<ScanStatus> {
    const normalize = (data: any): ScanStatus => ({ ...data, running: !!data?.running });
    if (isWails) return WailsApp.GetScanStatus().then(normalize);
    return authedFetch(`${apiBase}/api/scan/status`).then(r => r.json()).then(normalize);
}

export async function GetServerAccessKey(): Promise<{ key: string; is_default: boolean }> {
    const r = await authedFetch(`${apiBase}/api/auth/key`);
    if (!r.ok) throw new Error(`Failed to load access key (${r.status})`);
    return r.json();
}

export async function SetServerAccessKey(key: string): Promise<{ key: string; is_default: boolean }> {
    const r = await authedFetch(`${apiBase}/api/auth/key`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ key }),
    });
    const body = await r.json().catch(() => ({}));
    if (!r.ok) throw new Error(body.error || `Failed to change access key (${r.status})`);
    setAccessKey(body.key);
    return body;
}

export async function GetSettings(): Promise<config.Settings> {
    if (isWails) return WailsApp.GetSettings();
    return authedFetch(`${apiBase}/api/settings`).then(r => r.json());
}

export async function SaveSettings(settings: config.Settings): Promise<void> {
    if (isWails) return WailsApp.SaveSettings(settings);
    await authedFetch(`${apiBase}/api/settings`, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(settings)
    }).then(r => r.json());
}

export async function TestNeuralBackend(url: string): Promise<any> {
    if (isWails) return WailsApp.TestNeuralBackend(url);
    return authedFetch(`${apiBase}/api/settings/test-neural`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ url })
    }).then(async r => {
        if (!r.ok) {
            const err = await r.json().catch(() => ({ error: 'Unknown error' }));
            throw new Error(err.error || `HTTP ${r.status}`);
        }
        return r.json();
    });
}

export async function GetLocalNeuralStatus(): Promise<any> {
    if (window.go?.main?.App?.GetLocalNeuralStatus) {
        return window.go.main.App.GetLocalNeuralStatus();
    }
    return authedFetch(`${apiBase}/api/neural/local-status`).then(r => r.json()).catch(() => ({ supported: false }));
}

export async function GetServerNeuralStatus(): Promise<any> {
    if (isWails && window.go?.main?.App?.GetLocalNeuralStatus) {
        return window.go.main.App.GetLocalNeuralStatus();
    }
    return authedFetch(`${apiBase}/api/neural/local-status`).then(r => r.json()).catch(() => ({ supported: false }));
}

export async function DownloadLocalNeuralModel(modelId?: string): Promise<any> {
    if (modelId && window.go?.main?.App?.DownloadLocalNeuralModelByID) {
        return window.go.main.App.DownloadLocalNeuralModelByID(modelId);
    }
    if (window.go?.main?.App?.DownloadLocalNeuralModel) {
        return window.go.main.App.DownloadLocalNeuralModel();
    }
    return authedFetch(`${apiBase}/api/neural/download`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ model_id: modelId || '' })
    }).then(r => r.json());
}

export async function SwitchNeuralModel(modelId: string, clearEmbeddings = false): Promise<any> {
    if (isWails && window.go?.main?.App?.SwitchNeuralModel) {
        return window.go.main.App.SwitchNeuralModel(modelId, clearEmbeddings);
    }
    const r = await authedFetch(`${apiBase}/api/neural/switch-model`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ model_id: modelId, clear_embeddings: clearEmbeddings })
    });
    if (!r.ok) {
        const text = await r.text();
        throw new Error(text || `HTTP ${r.status}`);
    }
    return r.json();
}

export async function StartLocalNeuralServer(lan: boolean, port: number, modelId?: string): Promise<any> {
    if (modelId && window.go?.main?.App?.StartLocalNeuralServerForModel) {
        return window.go.main.App.StartLocalNeuralServerForModel(lan, port, modelId);
    }
    if (window.go?.main?.App?.StartLocalNeuralServer) {
        return window.go.main.App.StartLocalNeuralServer(lan, port);
    }
}

export async function StopLocalNeuralServer(): Promise<any> {
    if (window.go?.main?.App?.StopLocalNeuralServer) {
        return window.go.main.App.StopLocalNeuralServer();
    }
}

export async function GetResults(offset: number = 0, limit: number = 50): Promise<engine.ResultsResponse> {
    if (isWails) {
        return WailsApp.GetResults(offset, limit);
    }
    const params = new URLSearchParams({ offset: offset.toString(), limit: limit.toString() });
    return authedFetch(`${apiBase}/api/results?${params}`).then(r => r.json());
}

export async function GetDuplicateStats(): Promise<{ total_groups: number, total_files: number }> {
    if (isWails) return WailsApp.GetDuplicateStats();
    return authedFetch(`${apiBase}/api/results/stats`).then(r => r.json());
}

export async function GetThumbnails(path: string, duration: number, count: number, signal?: AbortSignal): Promise<string[]> {
    if (isWails) return WailsApp.GetThumbnails(path, duration, count);
    const params = new URLSearchParams({ path, duration: duration.toString(), count: count.toString() });
    return authedFetch(`${apiBase}/api/thumbnails?${params}`, { signal }).then(r => r.json());
}

export async function DeleteFiles(paths: string[]): Promise<void> {
    if (isWails) return WailsApp.DeleteFiles(paths);
    await authedFetch(`${apiBase}/api/files/delete`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ paths })
    });
}

export async function ExcludeGroup(label: string, files: string[]): Promise<void> {
    if (isWails) return WailsApp.ExcludeGroup(label, files);
    await authedFetch(`${apiBase}/api/exclude`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ label, files })
    }).then(r => r.json());
}

export async function GetIgnoredGroups(): Promise<db.IgnoredGroup[]> {
    if (isWails) return WailsApp.GetIgnoredGroups();
    return authedFetch(`${apiBase}/api/ignored-groups`).then(r => r.json());
}

export async function DeleteIgnoredGroup(id: number): Promise<void> {
    if (isWails) return WailsApp.DeleteIgnoredGroup(id);
    await authedFetch(`${apiBase}/api/ignored-groups/${id}`, { method: 'DELETE' });
}

export function EventsOn(eventName: string, callback: (data: any) => void) {
    if (isWails) {
        return WailsEventsOn(eventName, (data: any) => {
            if (eventName === 'system_log') {
                const line = typeof data === 'string' ? data : data.line;
                const l = line.toLowerCase();
                const isHttp = /"(GET|POST|PUT|DELETE|PATCH) .* HTTP\/[12]\.\d"/.test(line);
                const isSuccess = l.includes(' 200 ') || l.includes(' 304 ') || l.includes(' 204 ');
                const isError = l.includes('error') || l.includes('failed') || l.includes('panic') || l.includes(' 50');

                if (isHttp && (isSuccess || l.includes('favicon.ico')) && !isError) {
                    return;
                }
            }
            callback(data);
        });
    }
    if (!eventCallbacks[eventName]) {
        eventCallbacks[eventName] = [];
    }
    eventCallbacks[eventName].push(callback);
}

// Support functions that might be called
export async function RenameFile(oldPath: string, newPath: string): Promise<void> {
    if (isWails) return WailsApp.RenameFile(oldPath, newPath);
    await authedFetch(`${apiBase}/api/files/rename`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ oldPath, newPath })
    });
}

export async function OpenFile(path: string): Promise<void> {
    if (isWails) return WailsApp.OpenFile(path);
    await authedFetch(`${apiBase}/api/files/open`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ path })
    });
}

export async function ResetDB(): Promise<void> {
    await ClearPersistedLogs();
    if (isWails) return WailsApp.ResetDB();
    await authedFetch(`${apiBase}/api/db/reset`, { method: 'POST' });
}

export async function ExportDB(): Promise<void> {
    if (isWails) return WailsApp.ExportDB();
    throw new Error('Export is only supported in desktop mode');
}

export async function SaveLogToFile(content: string): Promise<void> {
    if (isWailsApp && window.go?.main?.App?.SaveLogToFile) {
        return window.go.main.App.SaveLogToFile(content);
    }
    // Web fallback: download as blob
    const blob = new Blob([content], { type: 'text/plain' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = `vdfusion_logs_${new Date().toISOString().slice(0, 19).replace(/:/g, '-')}.txt`;
    a.click();
    URL.revokeObjectURL(url);
}

export async function SaveSuspiciousFiles(content: string): Promise<void> {
    if (isWailsApp && window.go?.main?.App?.SaveSuspiciousFiles) {
        return window.go.main.App.SaveSuspiciousFiles(content);
    }
    // Web fallback: download as blob
    const blob = new Blob([content], { type: 'text/plain' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = 'suspicious_files.txt';
    a.click();
    URL.revokeObjectURL(url);
}

export async function ImportDB(): Promise<void> {
    if (isWails) return WailsApp.ImportDB();
    throw new Error('Import is only supported in desktop mode');
}

export async function CleanupDB(): Promise<number> {
    if (isWails) return WailsApp.CleanupDB();
    return authedFetch(`${apiBase}/api/db/cleanup`, { method: 'POST' }).then(r => r.json());
}

export async function PurgeBlacklist(): Promise<void> {
    if (isWails) return WailsApp.PurgeBlacklist();
    await authedFetch(`${apiBase}/api/db/purge-blacklist`, { method: 'POST' });
}

export async function ResetSettings(): Promise<void> {
    if (isWails) return WailsApp.ResetSettings();
    await authedFetch(`${apiBase}/api/db/reset-settings`, { method: 'POST' });
}

export async function GetSuspiciousFiles(): Promise<main.SuspiciousFile[]> {
    if (isWails) return WailsApp.GetSuspiciousFiles();
    return authedFetch(`${apiBase}/api/suspicious-files`).then(r => r.json());
}

export async function ListDirs(path: string): Promise<any> {
    if (isWails) return WailsApp.ListDirs(path);
    const params = new URLSearchParams({ path });
    return authedFetch(`${apiBase}/api/fs/ls?${params}`).then(r => r.json());
}

export async function GetStats(): Promise<any> {
    if (isWails) return WailsApp.GetStats();
    return authedFetch(`${apiBase}/api/stats`).then(r => r.json());
}

export async function CheckDependencies(): Promise<any> {
    if (isWails) return WailsApp.CheckDependencies();
    // In remote mode, the client doesn't strictly need local FFmpeg for core operations,
    // but the remote server does. Since this checks CLIENT state:
    return { ffmpeg: true, ffprobe: true, ffplay: true, missing: false, remote: true };
}

export async function DownloadDependencies(): Promise<void> {
    if (isWails) return WailsApp.DownloadDependencies();
    throw new Error('Download is only supported in desktop mode');
}

export async function GetDebugInfo(baseUrl?: string): Promise<any> {
    if (isWails && !baseUrl) return WailsApp.GetDebugInfo();
    let base = baseUrl ? normalizeUrl(baseUrl) : apiBase;
    if (base) {
        base = await resolveRemoteBase(base);
    }
    return authedFetch(`${base}/api/debug`).then(r => r.json());
}

export async function CheckForUpdates(): Promise<{ current: string, latest: string, url: string, notes: string, update_available: boolean }> {
    if (isWails) {
    }
    return authedFetch(`${apiBase}/api/updates/check`).then(r => r.json());
}
