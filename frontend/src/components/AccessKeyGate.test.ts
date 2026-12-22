import { describe, it, expect, vi, beforeEach } from 'vitest';
import { mount, flushPromises } from '@vue/test-utils';

vi.mock('../../wailsjs/go/main/App', () => ({}));
vi.mock('../../wailsjs/runtime/runtime', () => ({ EventsOn: vi.fn() }));
vi.mock('../db', () => ({ getDatabase: vi.fn(), syncSession: vi.fn() }));

const res = (status: number, body: any = {}) =>
  ({ status, ok: status >= 200 && status < 300, json: async () => body }) as Response;

describe('AccessKeyGate.vue', () => {
  beforeEach(() => {
    vi.resetModules();
    global.fetch = vi.fn() as any;
  });

  async function setup() {
    const api = await import('../api');
    const { default: AccessKeyGate } = await import('./AccessKeyGate.vue');
    const wrapper = mount(AccessKeyGate);
    return { api, wrapper };
  }

  it('stays hidden until a request is rejected with 401', async () => {
    const { wrapper } = await setup();
    expect(wrapper.find('.key-gate').exists()).toBe(false);
  });

  it('blocks on 401, rejects a wrong key, accepts the right one and releases the request', async () => {
    const { api, wrapper } = await setup();
    const fetchMock = vi.mocked(global.fetch);

    // 1) original request -> 401 ; 2) verify wrong key -> 401 ; 3) verify right key -> 200 ; 4) retried request -> 200
    fetchMock
      .mockResolvedValueOnce(res(401))
      .mockResolvedValueOnce(res(401))
      .mockResolvedValueOnce(res(200, { ok: true }))
      .mockResolvedValueOnce(res(200, { include_list: [] }));

    const pending = api.GetSettings();
    await flushPromises();
    expect(wrapper.find('.key-gate').exists()).toBe(true);

    const input = wrapper.find('input');
    await input.setValue('wrong-wrong-wrong');
    await wrapper.find('form').trigger('submit');
    await flushPromises();
    expect(wrapper.find('.key-gate').exists()).toBe(true);
    expect(wrapper.text()).toContain('not valid');

    await wrapper.find('input').setValue('amber-river-tiger');
    await wrapper.find('form').trigger('submit');
    await flushPromises();

    await expect(pending).resolves.toEqual({ include_list: [] });
    expect(wrapper.find('.key-gate').exists()).toBe(false);

    const retryInit = fetchMock.mock.calls[3][1] as RequestInit;
    expect(new Headers(retryInit.headers).get('Authorization')).toBe('Bearer amber-river-tiger');
  });

  it('tells the user when they are locked out', async () => {
    const { api, wrapper } = await setup();
    vi.mocked(global.fetch).mockResolvedValueOnce(res(401)).mockResolvedValueOnce(res(429));

    void api.GetSettings();
    await flushPromises();
    await wrapper.find('input').setValue('some-key-here');
    await wrapper.find('form').trigger('submit');
    await flushPromises();

    expect(wrapper.text()).toContain('Too many failed attempts');
    expect(wrapper.find('.key-gate').exists()).toBe(true);
  });
});
