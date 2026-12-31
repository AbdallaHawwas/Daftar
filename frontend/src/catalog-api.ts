import { api, type Row } from './api';

export type ProductPage = {
  items: Row[];
  total: number;
  page: number;
  page_size: number;
};

/** Shared by the catalog, product picker and cashier. */
export async function searchProducts(query: string, page = 1, pageSize = 30, options: {
  activeOnly?: boolean;
  signal?: AbortSignal;
} = {}): Promise<ProductPage> {
  const params = new URLSearchParams({ q: query.trim(), page: String(page), page_size: String(pageSize) });
  if (options.activeOnly) params.set('active_only', 'true');
  return api('catalog/products?' + params, { signal: options.signal });
}
