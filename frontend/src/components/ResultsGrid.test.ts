import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { mount, enableAutoUnmount } from '@vue/test-utils';
import ResultsGrid from './ResultsGrid.vue';
import * as api from '../api';

// Mounted grids register window key listeners; leaving them around lets stale instances swallow events.
enableAutoUnmount(afterEach);

vi.mock('../api', () => ({
  GetResults: vi.fn(),
  GetThumbnails: vi.fn(),
  GetSettings: vi.fn(),
  ExcludeGroup: vi.fn(),
  DeleteFiles: vi.fn(),
  OpenFile: vi.fn(),
  RenameFile: vi.fn(),
  GetStreamUrl: vi.fn(),
  EventsOn: vi.fn(),
  getConnectionConfig: vi.fn(() => ({ mode: 'local', url: '' })),
}));

describe('ResultsGrid.vue selection labels', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(api.GetSettings).mockResolvedValue({
      auto_fetch_thumbnails: false,
      thumbnails: 4,
      show_thumbnails: true,
      show_similarity: true,
      show_media_info: true,
    } as any);
    vi.mocked(api.GetResults).mockResolvedValue({
      groups: [
        {
          id: 1,
          files: [
            { path: '/a.mp4', size: 1000, duration: 10, width: 1920, height: 1080, similarity: 100 },
            { path: '/b.mp4', size: 2000, duration: 10, width: 1920, height: 1080, similarity: 100 },
          ],
        },
      ],
      total_groups: 1,
      total_files: 2,
    } as any);
  });

  it('renders correctly worded selection buttons', async () => {
    const wrapper = mount(ResultsGrid, {
      global: {
        provide: { showModal: vi.fn() },
      },
      props: { preview: false, scanning: false },
    });

    await new Promise((resolve) => setTimeout(resolve, 20));
    await wrapper.vm.$nextTick();

    const buttons = wrapper.findAll('.dropdown-content button');
    const buttonTexts = buttons.map((b) => b.text());

    expect(buttonTexts).toContain('Select Best (Largest)');
    expect(buttonTexts).toContain('Select Lowest Quality (Keep largest)');
    expect(buttonTexts).not.toContain('Select Best (Keep largest)');
  });
});


describe('ResultsGrid.vue thumbnail loading', () => {
  const file = (path: string) => ({ path, size: 1000, duration: 10, width: 1920, height: 1080, similarity: 100 });
  const flush = async (wrapper: any) => {
    for (let i = 0; i < 5; i++) {
      await new Promise((resolve) => setTimeout(resolve, 5));
      await wrapper.vm.$nextTick();
    }
  };
  const mountGrid = () =>
    mount(ResultsGrid, { global: { provide: { showModal: vi.fn() } }, props: { preview: false, scanning: false } });

  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(api.GetSettings).mockResolvedValue({
      auto_fetch_thumbnails: true,
      thumbnails: 4,
      show_thumbnails: true,
      show_similarity: true,
      show_media_info: true,
    } as any);
  });

  it('loads thumbnails for expanded groups without any click', async () => {
    vi.mocked(api.GetResults).mockResolvedValue({
      items: [{ id: 'g1', files: [file('/a.mp4'), file('/b.mp4')] }],
      total: 1,
      total_files: 2,
    } as any);
    vi.mocked(api.GetThumbnails).mockResolvedValue(['data:image/jpeg;base64,AAA']);

    const wrapper = mountGrid();
    await flush(wrapper);

    expect(api.GetThumbnails).toHaveBeenCalledTimes(2);
    expect(wrapper.findAll('img.thumb-img').length).toBe(2);
  });

  it('shows Retry after a failure, does not cache it, and recovers', async () => {
    vi.mocked(api.GetResults).mockResolvedValue({
      items: [{ id: 'g1', files: [file('/a.mp4'), file('/b.mp4')] }],
      total: 1,
      total_files: 2,
    } as any);
    vi.mocked(api.GetThumbnails).mockRejectedValue(new Error('boom'));
    vi.spyOn(console, 'error').mockImplementation(() => {});

    const wrapper = mountGrid();
    await flush(wrapper);

    const retry = wrapper.findAll('button.fetch-btn').filter((b) => b.text() === 'Retry');
    expect(retry.length).toBe(2);

    vi.mocked(api.GetThumbnails).mockResolvedValue(['data:image/jpeg;base64,OK']);
    await retry[0].trigger('click');
    await flush(wrapper);

    expect(wrapper.findAll('img.thumb-img').length).toBe(1);
    expect(wrapper.findAll('button.fetch-btn').filter((b) => b.text() === 'Retry').length).toBe(1);
  });

  it('never runs more than 4 thumbnail requests at once', async () => {
    const paths = Array.from({ length: 12 }, (_, i) => `/f${i}.mp4`);
    vi.mocked(api.GetResults).mockResolvedValue({
      items: [
        { id: 'g1', files: paths.slice(0, 6).map(file) },
        { id: 'g2', files: paths.slice(6).map(file) },
      ],
      total: 2,
      total_files: 12,
    } as any);

    let active = 0;
    let peak = 0;
    const releasers: Array<() => void> = [];
    vi.mocked(api.GetThumbnails).mockImplementation(() => {
      active++;
      peak = Math.max(peak, active);
      return new Promise<string[]>((resolve) => {
        releasers.push(() => {
          active--;
          resolve(['data:image/jpeg;base64,AAA']);
        });
      });
    });

    const wrapper = mountGrid();
    await flush(wrapper);
    expect(peak).toBe(4);

    while (releasers.length) {
      releasers.shift()!();
      await flush(wrapper);
    }
    expect(api.GetThumbnails).toHaveBeenCalledTimes(12);
    expect(peak).toBe(4);
  });
});

describe('ResultsGrid.vue keyboard shortcuts', () => {
  const file = (path: string) => ({ path, size: 1000, duration: 10, width: 1920, height: 1080, similarity: 100 });

  beforeEach(() => {
    vi.clearAllMocks();
    document.body.innerHTML = '';
    vi.mocked(api.GetSettings).mockResolvedValue({
      auto_fetch_thumbnails: false,
      thumbnails: 4,
      show_thumbnails: false,
      show_similarity: true,
      show_media_info: true,
    } as any);
    vi.mocked(api.GetResults).mockResolvedValue({
      items: [{ id: 'g1', files: [file('/a.mp4'), file('/b.mp4')] }],
      total: 1,
      total_files: 2,
    } as any);
  });

  const mountVisible = async () => {
    const wrapper = mount(ResultsGrid, {
      attachTo: document.body,
      global: { provide: { showModal: vi.fn() } },
      props: { preview: false, scanning: false },
    });
    // happy-dom has no layout; pretend the grid is on screen
    (wrapper.element as any).getClientRects = () => [{}];
    await new Promise((resolve) => setTimeout(resolve, 20));
    await wrapper.vm.$nextTick();
    return wrapper;
  };

  const settle = () => new Promise((resolve) => setTimeout(resolve, 20));

  const press = (target: EventTarget, key = ' ') =>
    target.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true }));

  it('Space selects the focused group when the grid is on screen', async () => {
    const wrapper = await mountVisible();
    press(window);
    await settle();
    expect(wrapper.emitted('selection-change')).toBeTruthy();
    wrapper.unmount();
  });

  it('ignores keys while a modal or the video preview is open', async () => {
    const wrapper = await mountVisible();
    const overlay = document.createElement('div');
    overlay.className = 'video-preview-overlay';
    document.body.appendChild(overlay);

    press(window);
    await settle();
    expect(wrapper.emitted('selection-change')).toBeFalsy();
    wrapper.unmount();
  });

  it('leaves Space to a focused button instead of toggling a selection', async () => {
    const wrapper = await mountVisible();
    const button = document.createElement('button');
    document.body.appendChild(button);
    button.focus();

    press(button);
    await settle();
    expect(wrapper.emitted('selection-change')).toBeFalsy();
    wrapper.unmount();
  });

  it('ignores keys while another tab hides the grid', async () => {
    const wrapper = await mountVisible();
    (wrapper.element as any).getClientRects = () => [];

    press(window);
    await settle();
    expect(wrapper.emitted('selection-change')).toBeFalsy();
    wrapper.unmount();
  });
});

describe('ResultsGrid.vue overlapping groups', () => {
  const file = (path: string) => ({ path, size: 1000, duration: 10, width: 1920, height: 1080, similarity: 95 });
  // /a is in g1 and g3, /b in g1 and g2, /c in g2 and g3: three groups, four distinct files
  const initial = {
    items: [
      { id: 'g1', files: [file('/a'), file('/b')] },
      { id: 'g2', files: [file('/b'), file('/c')] },
      { id: 'g3', files: [file('/c'), file('/d'), file('/a')] },
    ],
    total: 3,
    total_files: 4,
  };
  const settle = async (wrapper: any) => {
    for (let i = 0; i < 5; i++) {
      await new Promise((r) => setTimeout(r, 5));
      await wrapper.vm.$nextTick();
    }
  };
  const mountGrid = async () => {
    const wrapper = mount(ResultsGrid, {
      global: { provide: { showModal: vi.fn().mockResolvedValue(true) } },
      props: { preview: false, scanning: false },
    });
    await settle(wrapper);
    return wrapper;
  };
  const idsOf = (wrapper: any) => (wrapper.vm as any).results.map((g: any) => g.id);

  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(api.GetSettings).mockResolvedValue({
      auto_fetch_thumbnails: false, thumbnails: 4, show_thumbnails: false, show_similarity: true, show_media_info: true,
    } as any);
    vi.mocked(api.DeleteFiles).mockResolvedValue(undefined as any);
    vi.mocked(api.ExcludeGroup).mockResolvedValue(undefined as any);
  });

  it('reports the distinct file count from the server', async () => {
    vi.mocked(api.GetResults).mockResolvedValue(initial as any);
    const wrapper = await mountGrid();
    expect((wrapper.vm as any).totalFiles).toBe(4);
    expect((wrapper.vm as any).totalResults).toBe(3);
  });

  it('deleting one file removes it from every group that lists it and recounts', async () => {
    vi.mocked(api.GetResults)
      .mockResolvedValueOnce(initial as any)
      // what the server holds after deleting /b: g1 and g2 fall below two files
      .mockResolvedValue({ items: [], total: 1, total_files: 3 } as any);
    const wrapper = await mountGrid();

    await (wrapper.vm as any).deleteItem('/b');
    await settle(wrapper);

    expect(api.DeleteFiles).toHaveBeenCalledWith(['/b']);
    expect(idsOf(wrapper)).toEqual(['g3']);
    expect((wrapper.vm as any).results.some((g: any) => g.files.some((f: any) => f.path === '/b'))).toBe(false);
    expect((wrapper.vm as any).totalFiles).toBe(3);
    expect((wrapper.vm as any).totalResults).toBe(1);
  });

  it('"not a match" only changes groups that hold two of the excluded files', async () => {
    vi.mocked(api.GetResults)
      .mockResolvedValueOnce(initial as any)
      .mockResolvedValue({ items: [], total: 2, total_files: 4 } as any);
    const wrapper = await mountGrid();
    (wrapper.vm as any).selectedItems = { '/a': true, '/b': true };

    await (wrapper.vm as any).markNotMatch();
    await settle(wrapper);

    expect(api.ExcludeGroup).toHaveBeenCalledTimes(1);
    expect(vi.mocked(api.ExcludeGroup).mock.calls[0][1].sort()).toEqual(['/a', '/b']);
    // g1 held both and is gone; g2 keeps /b and g3 keeps /a, because those matches are still valid
    expect(idsOf(wrapper)).toEqual(['g2', 'g3']);
    const paths = (id: string) => (wrapper.vm as any).results.find((g: any) => g.id === id).files.map((f: any) => f.path);
    expect(paths('g2')).toContain('/b');
    expect(paths('g3')).toContain('/a');
    expect((wrapper.vm as any).totalFiles).toBe(4);
  });
});
