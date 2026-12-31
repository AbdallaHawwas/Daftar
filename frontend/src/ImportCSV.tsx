import { useRef, useState } from 'react';
import { Download, Upload } from 'lucide-react';
import { post } from './api';
import './import-csv.css';

type Kind = 'products' | 'parties';
type ImportRow = {line:number;code:string;name:string;errors:string[]};
type Preview = {rows:ImportRow[];ready:boolean;imported:number};

const templates: Record<Kind,string> = {
  products: 'code,name,barcode,type,unit,retail_price,wholesale_price,tax,reorder_level,category,price_includes_tax\r\nP-001,منتج تجريبي,,stock,قطعة,50,45,14,5,بقالة,true\r\n',
  parties: 'code,name,email,phone,credit_limit\r\nC-001,عميل تجريبي,,,0\r\n',
};

export default function ImportCSV({onImported}: {onImported?:()=>void}) {
  const [kind,setKind]=useState<Kind>('products');
  const [selected,setSelected]=useState<File|null>(null);
  const [preview,setPreview]=useState<Preview|null>(null);
  const [busy,setBusy]=useState<'preview'|'apply'|null>(null);
  const [error,setError]=useState('');
  const [confirmed,setConfirmed]=useState(false);
  const [done,setDone]=useState<number|null>(null);
  const input=useRef<HTMLInputElement>(null);
  const snapshot=useRef<{kind:Kind;csv:string}|null>(null);
  const inFlight=useRef(false);

  const reset=()=>{setPreview(null);setError('');setConfirmed(false);setDone(null);snapshot.current=null;};
  function downloadTemplate(){
    const blob=new Blob(['\uFEFF',templates[kind]],{type:'text/csv;charset=utf-8'});
    const url=URL.createObjectURL(blob);
    const link=document.createElement('a');
    link.href=url;link.download=kind==='products'?'daftar-products.csv':'daftar-customers.csv';link.click();
    window.setTimeout(()=>URL.revokeObjectURL(url),1000);
  }
  async function previewFile(){
    if(!selected || inFlight.current)return;
    reset();inFlight.current=true;setBusy('preview');
    try {
      if(!/\.csv$/i.test(selected.name) || selected.size>256*1024 || selected.size===0)throw Error('اختَر ملف CSV غير فارغ لا يتجاوز 256 كيلوبايت.');
      let csv: string;
      try {csv=new TextDecoder('utf-8',{fatal:true}).decode(await selected.arrayBuffer());}
      catch {throw Error('احفظ الملف من Excel بصيغة CSV UTF-8 ثم أعد اختياره.');}
      const data={kind,csv};
      const report:Preview=await post('imports/preview',data);
      snapshot.current=data;setPreview(report);
    } catch(e){setError((e as Error).message);}
    finally {inFlight.current=false;setBusy(null);}
  }
  async function apply(){
    if(!snapshot.current || !preview?.ready || !confirmed || inFlight.current || done!==null)return;
    inFlight.current=true;setBusy('apply');setError('');
    try {
      const report:Preview=await post('imports/apply',snapshot.current);
      setPreview(report);setConfirmed(false);
      if(report.imported>0){setDone(report.imported);onImported?.();}
      else if(!report.ready){setError('الملف أو حالة السجلات تغيّرت. راجع أخطاء الصفوف. لم تُضف أي بيانات.');}
    } catch(e){setError((e as Error).message);}
    finally {inFlight.current=false;setBusy(null);}
  }

  return <section className="card daftar-import" dir="rtl" aria-labelledby="import-title">
    <h2 id="import-title">استيراد المنتجات والعملاء</h2>
    <p>نزّل القالب وافتحه في Excel، ثم احفظه بصيغة <bdi>CSV UTF-8</bdi>. ملفات <bdi>XLSX</bdi> غير مدعومة مباشرة. الحد الأقصى 250 صفًا.</p>
    <div className="daftar-import-fields">
      <label>نوع السجلات
        <select value={kind} disabled={!!busy} onChange={e=>{setKind(e.target.value as Kind);setSelected(null);if(input.current)input.current.value='';reset();}}>
          <option value="products">المنتجات</option><option value="parties">العملاء</option>
        </select>
      </label>
      <label>ملف CSV<input ref={input} type="file" accept=".csv,text/csv" disabled={!!busy} onChange={e=>{setSelected(e.target.files?.[0]??null);reset();}}/></label>
    </div>
    <div className="daftar-import-actions">
      <button type="button" className="secondary" disabled={!!busy} onClick={downloadTemplate}><Download size={17}/> تنزيل القالب</button>
      <button type="button" className="primary" disabled={!selected||!!busy} onClick={previewFile}><Upload size={17}/> {busy==='preview'?'جارٍ الفحص…':'معاينة الملف'}</button>
    </div>
    {error&&<p className="alert error" role="alert">{error}</p>}
    {preview&&<div className="daftar-import-preview">
      <h3>نتيجة الفحص: {preview.rows.length} صف</h3>
      {done!==null?<p role="status">تمت إضافة {done} سجل بنجاح. السجلات السابقة لم تتغيّر.</p>:<p role="status">{preview.ready?'الصفوف سليمة. لا يُحفظ شيء قبل التأكيد.':'صحّح الصفوف المعلّمة في الملف ثم أعد المعاينة.'}</p>}
      <div className="table-wrap">
        <table>
          <thead><tr><th scope="col">السطر</th><th scope="col">الكود</th><th scope="col">الاسم</th><th scope="col">النتيجة</th></tr></thead>
          <tbody>{preview.rows.map(row=><tr key={row.line}>
            <td>{row.line}</td><td><bdi>{row.code||'—'}</bdi></td><td>{row.name||'—'}</td>
            <td>{row.errors.length?<ul>{row.errors.map((e,index)=><li key={index}>{e}</li>)}</ul>:'جاهز'}</td>
          </tr>)}</tbody>
        </table>
      </div>
      {preview.ready&&done===null&&<div className="daftar-import-commit">
        <label><input type="checkbox" checked={confirmed} disabled={!!busy} onChange={e=>setConfirmed(e.target.checked)}/> أؤكد إضافة الصفوف المعروضة إلى الشركة الحالية.</label>
        <button type="button" className="primary" disabled={!confirmed||!!busy} onClick={apply}>{busy==='apply'?'جارٍ الاستيراد…':'تأكيد الاستيراد'}</button>
      </div>}
    </div>}
  </section>;
}
