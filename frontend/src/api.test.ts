import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import * as WailsApp from '../wailsjs/go/main/App';

// We need to mock the module before importing api.ts
vi.mock('../wailsjs/go/main/App', () => ({
    StartScan: vi.fn(),
    StopScan: vi.fn(),
    GetSettings: vi.fn(),
    SaveSettings: vi.fn(),
    GetResults: vi.fn(),
    GetThumbnails: vi.fn(),
    DeleteFiles: vi.fn(),
    ExcludeGroup: vi.fn(),
    GetIgnoredGroups: vi.fn(),
    DeleteIgnoredGroup: vi.fn(),
    RenameFile: vi.fn(),
    OpenFile: vi.fn(),
    ResetDB: vi.fn(),
    CleanupDB: vi.fn(),
    GetSuspiciousFiles: vi.fn(),
    GetDuplicateStats: vi.fn(),
}));

describe('API Service (Wails Mode)', () => {
    beforeEach(() => {
        // Mock window.go to simulate Wails environment
        window.go = { main: { App: {} } };
        window.runtime = { EventsOn: vi.fn(), EventsOnMultiple: vi.fn() };
        vi.resetModules();
    });

    afterEach(() => {
        delete window.go;
        delete window.runtime;
        vi.clearAllMocks();
    });

    it('StartScan calls WailsApp.StartScan', async () => {
        // We need to re-import api to pick up the window.go change
        const api = await import('./api');
        const paths = ['/tmp'];
        
        await api.StartScan(paths);
        expect(WailsApp.StartScan).toHaveBeenCalledWith(paths);
    });

    it('StopScan calls WailsApp.StopScan', async () => {
        const api = await import('./api');
        await api.StopScan();
        expect(WailsApp.StopScan).toHaveBeenCalled();
    });

    it('GetSettings calls WailsApp.GetSettings', async () => {
        const api = await import('./api');
        const mockSettings = { include_list: [] } as any;
        vi.mocked(WailsApp.GetSettings).mockResolvedValue(mockSettings);

        const result = await api.GetSettings();
        expect(WailsApp.GetSettings).toHaveBeenCalled();
        expect(result).toBe(mockSettings);
    });
});

describe('API Service (Web Mode)', () => {
    beforeEach(() => {
        // Ensure window.go is undefined
        delete window.go;
        delete window.runtime;
        vi.resetModules();
        
        // Mock global fetch
        global.fetch = vi.fn();
    });

    afterEach(() => {
        vi.clearAllMocks();
    });

    it('StartScan calls fetch', async () => {
        const api = await import('./api');
        const paths = ['/tmp'];
        
        vi.mocked(global.fetch).mockResolvedValue({
            ok: true,
            status: 200,
            json: async () => ({})
        } as Response);

        await api.StartScan(paths);
        
        expect(global.fetch).toHaveBeenCalledWith(expect.stringContaining('/api/scan/start'), expect.objectContaining({
            method: 'POST',
            body: JSON.stringify({ paths })
        }));
    });

    it('GetSettings calls fetch', async () => {
        const api = await import('./api');
        const mockSettings = { include_list: [] };
        
        vi.mocked(global.fetch).mockResolvedValue({
            ok: true,
            status: 200,
            json: async () => mockSettings
        } as Response);

        const result = await api.GetSettings();
        
        expect(global.fetch).toHaveBeenCalledWith(expect.stringContaining('/api/settings'), expect.anything());
        expect(result).toEqual(mockSettings);
    });
    it('sends the stored access key as a bearer token', async () => {
        const api = await import('./api');
        api.setAccessKey('amber-river-tiger');

        vi.mocked(global.fetch).mockResolvedValue({
            ok: true,
            status: 200,
            json: async () => ({})
        } as Response);

        await api.GetSettings();

        const init = vi.mocked(global.fetch).mock.calls.at(-1)![1] as RequestInit;
        expect(new Headers(init.headers).get('Authorization')).toBe('Bearer amber-river-tiger');
        expect(api.GetStreamUrl('/a.mp4')).toContain('key=amber-river-tiger');
    });
    it('waits for the access key gate on 401 and retries with the submitted key', async () => {
        const api = await import('./api');
        vi.mocked(global.fetch)
            .mockResolvedValueOnce({ status: 401, ok: false, json: async () => ({}) } as Response)
            .mockResolvedValueOnce({ status: 200, ok: true, json: async () => ({ include_list: [] }) } as Response);

        const pending = api.GetSettings();
        await new Promise(r => setTimeout(r, 0));
        expect(global.fetch).toHaveBeenCalledTimes(1);

        api.submitAccessKey('  maple-otter-cedar ');
        await pending;

        expect(global.fetch).toHaveBeenCalledTimes(2);
        const retryInit = vi.mocked(global.fetch).mock.calls[1][1] as RequestInit;
        expect(new Headers(retryInit.headers).get('Authorization')).toBe('Bearer maple-otter-cedar');
        expect(api.GetStreamUrl('/a.mp4')).toContain('key=maple-otter-cedar');
    });
    it('throws the server error message on a failed request', async () => {
        const api = await import('./api');
        vi.mocked(global.fetch).mockResolvedValue({
            ok: false,
            status: 500,
            json: async () => ({ error: 'failed to delete 1 of 2 file(s)' })
        } as Response);

        await expect(api.DeleteFiles(['/a.mp4'])).rejects.toThrow('failed to delete 1 of 2 file(s)');
    });

    it('reports a locked-out client with a clear message', async () => {
        const api = await import('./api');
        vi.mocked(global.fetch).mockResolvedValue({
            ok: false,
            status: 429,
            json: async () => ({ error: 'too many failed attempts, try again later' })
        } as Response);

        await expect(api.GetSettings()).rejects.toThrow('too many failed attempts');
    });
});
