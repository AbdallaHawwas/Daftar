import { type ReactNode } from 'react';
import { Empty, Status } from './ui';
import { formatMoney, type Row } from './api';
import './catalog.css';

export function ProductGrid({ rows, actions }: { rows: Row[]; actions: (r: Row) => ReactNode }) {
  if (!rows.length) return <Empty text="لا توجد منتجات مطابقة" detail="غيّر كلمة البحث أو أضف منتجًا جديدًا." />;
  return <div className="product-catalog-grid">{rows.map((row) =>
    <article key={row.id} className="product-catalog-item">
      <div className="product-catalog-title"><h3>{row.name}</h3><Status value={row.active ? 'active' : 'suspended'}/></div>
      <small><bdi>{row.code}</bdi>{row.data.barcode && <> · <bdi>{row.data.barcode}</bdi></>}</small>
      <div className="product-catalog-price"><strong>{formatMoney(row.data.retail_price)} ج.م</strong>
        {row.data.category && <span>{row.data.category}</span>}</div>
      <div className="row-actions">{actions(row)}</div>
    </article>
  )}</div>;
}
