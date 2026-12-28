import { afterEach, describe, expect, it, vi } from 'vitest';
import { searchProducts } from './catalog-api';

afterEach(() => { vi.unstubAllGlobals(); });

describe('product catalog client', () => {
  it('encodes resource search and preserves paging and active scope', async () => {
    const result = { items: [{ id: 7, code: 'P-7' }], total: 1010, page: 2, page_size: 50 };
    const fetch = vi.fn().mockResolvedValue({ ok: true, json: async () => result });
    vi.stubGlobal('fetch', fetch);
    const controller = new AbortController();
    await expect(searchProducts('  حليب 50%_! ', 2, 50, { activeOnly: true, signal: controller.signal })).resolves.toEqual(result);
    const [target, options] = fetch.mock.calls[0];
    const parsed = new URL(target, 'http://localhost');
    expect(parsed.pathname).toBe('/api/catalog/products');
    expect(Object.fromEntries(parsed.searchParams)).toEqual({ q: 'حليب 50%_!', page: '2', page_size: '50', active_only: 'true' });
    expect(options.signal).toBe(controller.signal);
  });

  it('leaves inactive products visible to the management catalog', async () => {
    const fetch = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ items: [] }) });
    vi.stubGlobal('fetch', fetch);
    await searchProducts('');
    const parsed = new URL(fetch.mock.calls[0][0], 'http://localhost');
    expect(parsed.searchParams.has('active_only')).toBe(false);
  });
});
