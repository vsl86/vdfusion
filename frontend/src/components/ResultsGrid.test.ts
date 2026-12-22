import { describe, it, expect, vi, beforeEach } from 'vitest';
import { mount } from '@vue/test-utils';
import ResultsGrid from './ResultsGrid.vue';
import * as api from '../api';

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
