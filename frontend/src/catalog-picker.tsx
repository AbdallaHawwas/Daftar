import { useEffect, useId, useState } from 'react';
import { searchProducts } from './catalog-api';
import type { Row } from './api';
import './catalog.css';

export function CatalogProductPicker({ id, name, onSelect, disabled = false, label }: {
  id: number; name?: string; onSelect: (row: Row) => void; disabled?: boolean; label: string;
}) {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const [page, setPage] = useState(1);
  const [rows, setRows] = useState<Row[]>([]);
  const [total, setTotal] = useState(0);
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(false);
  const popup = useId();
  const size = 10;
  useEffect(()=>{
    if (!open || disabled) return;
    const controller = new AbortController();
    setLoading(true);
    setError('');
    const timer = window.setTimeout(async ()=>{
      try {
        const result=await searchProducts(query,page,size,{activeOnly:true,signal:controller.signal});
        if(!controller.signal.aborted){setRows(result.items);setTotal(result.total);}
      } catch(problem) {
        if(!controller.signal.aborted){setRows([]);setTotal(0);setError((problem as Error).message);}
      } finally {
        if(!controller.signal.aborted)setLoading(false);
      }
    },query?180:0);
    return ()=>{clearTimeout(timer);controller.abort();};
  },[open,disabled,query,page]);
  return <div className="catalog-product-picker">
    <button type="button" disabled={disabled} className="secondary" aria-label={label} aria-expanded={open&&!disabled}
      aria-controls={open&&!disabled?popup:undefined} onClick={()=>{setOpen(!open);setQuery('');setPage(1);}}>
      {name || (id ? 'منتج رقم '+id : 'اختر المنتج')}
    </button>
    {open&&!disabled&&<div id={popup} className="catalog-product-options">
      <input aria-label="بحث عن منتج بالاسم أو الكود أو الباركود" placeholder="اسم، كود أو باركود…" autoFocus value={query} maxLength={100} onChange={e=>{setQuery(e.target.value);setPage(1);}}
        onKeyDown={e=>{if(e.key==='Enter')e.preventDefault();if(e.key==='Escape'){e.stopPropagation();setOpen(false);}}}/>
      {loading?<span role="status">جارٍ البحث…</span>:error?<span role="alert">{error}</span>:rows.length?
        <ul>{rows.map(row=><li key={row.id}><button type="button" className="text-button" onClick={()=>{onSelect(row);setOpen(false);}}>
          {row.name} · <bdi>{row.code}</bdi></button></li>)}</ul>:<span>لا توجد منتجات مطابقة</span>}
      {total>size&&<div className="catalog-product-nav">
        <button type="button" className="text-button" disabled={loading||page===1} onClick={()=>setPage(page-1)}>السابق</button>
        <button type="button" className="text-button" disabled={loading||page*size>=total} onClick={()=>setPage(page+1)}>التالي</button>
      </div>}
    </div>}
  </div>;
}
