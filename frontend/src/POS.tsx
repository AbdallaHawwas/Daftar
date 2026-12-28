import {useEffect, useMemo, useRef, useState} from 'react';
import {createPortal} from 'react-dom';
import {Barcode, ChevronLeft, ChevronRight, CircleCheck, Minus, Plus, Printer, ScanLine, Trash2} from 'lucide-react';
import {api, post, formatMoney as fm, type Row} from './api';
import {searchProducts, type ProductPage} from './catalog-api';
import {Scanner} from './catalog-scanner';
import {Field, Modal} from './ui';
import './pos.css';

type Method = 'cash' | 'card' | 'wallet' | 'instapay' | 'bank';
type Line = {product_id: number; quantity: string};
type CartLine = Line & {name: string; code: string};
type Tender = {method: Method; amount: string};
type Base = {warehouse_id: number; customer_id: number; lines: Line[]};
type Checkout = Base & {payments: Tender[]; quoted_total: string; on_credit: boolean};
type Queued = {key: string; payload: Checkout};
type Held = {
  id: string; savedAt: number; warehouse: number; customer: number;
  cart: CartLine[]; payments: Tender[]; credit: boolean; cashReceived: string;
};
type Receipt = {
  document_id: number; number: string; company: string; currency: string; date: string; customer: string;
  lines: {name: string; quantity: string; net: string; tax_amount: string}[];
  net: string; tax: string; total: string; paid: string; due: string; payments: Tender[];
};
type QuoteState = {signature: string; data: Receipt};

const methods: Record<Method, string> = {cash: 'نقدي', card: 'بطاقة', wallet: 'محفظة', instapay: 'إنستاباي', bank: 'تحويل بنكي'};
const size = 24;
const blankPayment: Tender = {method: 'cash', amount: ''};
const emptyPage: ProductPage = {items: [], page: 1, page_size: size, total: 0};

function cents(value: string): bigint | null {
  if (!/^\d{1,12}(\.\d{0,2})?$/.test(value)) return null;
  const [whole, part = ''] = value.split('.');
  return BigInt(whole) * 100n + BigInt(part.padEnd(2, '0'));
}

function currencyText(value: bigint): string {
  return (value / 100n).toString() + '.' + (value % 100n).toString().padStart(2, '0');
}

function readPending(storageKey: string): Queued | null {
  try {
    const saved = JSON.parse(sessionStorage.getItem(storageKey) || 'null') as Partial<Queued> | null;
    return saved && typeof saved.key === 'string' && saved.payload && Array.isArray(saved.payload.lines) ? saved as Queued : null;
  } catch {return null}
}

function writePending(key: string, request: Queued | null) {
  try {
    if (request) sessionStorage.setItem(key, JSON.stringify(request));
    else sessionStorage.removeItem(key);
  } catch { /* Current-tab retries remain protected by component state. */ }
}

function readHeld(storageKey: string): Held[] {
  try {
    const parsed: unknown = JSON.parse(sessionStorage.getItem(storageKey) || '[]');
    return Array.isArray(parsed) ? parsed.filter(item =>
      typeof item?.id === 'string' && typeof item.savedAt === 'number' &&
      Array.isArray(item.cart) && item.cart.length > 0 && Array.isArray(item.payments)).slice(0, 20) : [];
  } catch {return []}
}

function receiptAmount(row: Receipt['lines'][number]) {
  const net = cents(row.net) || 0n, tax = cents(row.tax_amount) || 0n;
  return currencyText(net + tax);
}

export default function POS({scopeKey = 'active', canCredit = false, onCompleted}: {scopeKey?: string; canCredit?: boolean; onCompleted?: () => void}) {
  const storageKey = 'daftar:pos:pending:' + scopeKey;
  const holdsKey = 'daftar:pos:held:' + scopeKey;
  const [query, setQuery] = useState('');
  const [page, setPage] = useState(1);
  const [products, setProducts] = useState(emptyPage);
  const [productBusy, setProductBusy] = useState(false);
  const [productError, setProductError] = useState('');
  const [setupError, setSetupError] = useState('');
  const [warehouses, setWarehouses] = useState<Row[]>([]);
  const [customers, setCustomers] = useState<Row[]>([]);
  const [warehouse, setWarehouse] = useState(0);
  const [customer, setCustomer] = useState(0);
  const [cart, setCart] = useState<CartLine[]>([]);
  const [quoted, setQuoted] = useState<QuoteState | null>(null);
  const [quoteError, setQuoteError] = useState('');
  const [quoteVersion, setQuoteVersion] = useState(0);
  const [payments, setPayments] = useState<Tender[]>([{...blankPayment}]);
  const [credit, setCredit] = useState(false);
  const [cashReceived, setCashReceived] = useState('');
  const [held, setHeld] = useState<Held[]>(() => readHeld(holdsKey));
  const [holdInfo, setHoldInfo] = useState('');
  const [pending, setPending] = useState<Queued | null>(() => readPending(storageKey));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [receipt, setReceipt] = useState<Receipt | null>(null);
  const [width, setWidth] = useState<58 | 80>(80);
  const [scanner, setScanner] = useState(false);
  const searchInput = useRef<HTMLInputElement>(null);
  const sending = useRef(false);
  const exactScan = useRef(false);

  useEffect(() => {
    let active = true;
    Promise.all([api('resources/warehouses'), api('resources/parties')]).then(([stores, parties]: [Row[], Row[]]) => {
      if (!active) return;
      const available = stores.filter(row => row.active);
      setWarehouses(available);
      setWarehouse(available.find(row => row.code === 'MAIN')?.id ?? available[0]?.id ?? 0);
      setCustomers(parties.filter(row => row.active && ['customer', 'both'].includes(row.data?.type) && !row.data?.system_walk_in));
    }).catch((e: Error) => {if (active) setSetupError(e.message)});
    return () => {active = false};
  }, [scopeKey]);

  useEffect(() => {
    const controller = new AbortController();
    const timeout = window.setTimeout(() => {
      setProductBusy(true); setProductError('');
      searchProducts(query, page, size, {activeOnly: true, signal: controller.signal})
        .then(result => {if (!controller.signal.aborted) setProducts(result)})
        .catch((e: Error) => {if (!controller.signal.aborted) setProductError(e.message)})
        .finally(() => {if (!controller.signal.aborted) setProductBusy(false)});
    }, query ? 170 : 0);
    return () => {window.clearTimeout(timeout); controller.abort()};
  }, [query, page]);

  useEffect(() => {
    function focusSearch(event: KeyboardEvent) {
      if (pending || receipt || scanner || event.key !== '/' || event.ctrlKey || event.metaKey) return;
      if (event.target instanceof HTMLElement && event.target.closest('input,textarea,select,[contenteditable=true]')) return;
      event.preventDefault(); searchInput.current?.focus();
    }
    window.addEventListener('keydown', focusSearch);
    return () => window.removeEventListener('keydown', focusSearch);
  }, [pending, receipt, scanner]);

  const base = useMemo<Base>(() => ({
    warehouse_id: warehouse, customer_id: customer,
    lines: cart.map(({product_id, quantity}) => ({product_id, quantity})),
  }), [warehouse, customer, cart]);
  const signature = JSON.stringify(base);
  useEffect(() => {
    const controller = new AbortController();
    setQuoteError('');
    if (pending || !warehouse || !cart.length || cart.some(line => !/^\d+(\.\d{1,6})?$/.test(line.quantity) || Number(line.quantity) <= 0)) return;
    const timeout = window.setTimeout(() => {
      api('pos/quote', {method: 'POST', body: signature, signal: controller.signal}).then((data: Receipt) => {
        if (!controller.signal.aborted) setQuoted({signature, data});
      }).catch((e: Error) => {if (!controller.signal.aborted) setQuoteError(e.message)});
    }, 170);
    return () => {window.clearTimeout(timeout); controller.abort()};
  }, [signature, pending, warehouse, cart, quoteVersion]);

  const quote = quoted?.signature === signature ? quoted.data : null;
  const total = quote ? cents(quote.total) : null;
  const manualAmounts = payments.map(tender => tender.amount ? cents(tender.amount) : 0n);
  const paid = manualAmounts.reduce<bigint>((sum, amount) => sum + (amount ?? 0n), 0n);
  const allAmountsValid = manualAmounts.every(amount => amount !== null);
  const creditSale = canCredit && credit;
  const cashOnly = !creditSale && payments.length === 1 && payments[0].method === 'cash';
  const cash = cashReceived ? cents(cashReceived) : null;
  const change = cashOnly && total !== null && cash !== null && cash >= total ? cash - total : null;
  const funded = total !== null && (cashOnly ? (!cashReceived || (cash !== null && cash >= total))
    : allAmountsValid && paid <= total && (creditSale || paid === total));

  function add(row: Row) {
    if (pending || !Number.isFinite(Number(row.id))) return;
    setError('');
    setCart(lines => {
      const existing = lines.find(line => line.product_id === Number(row.id));
      return existing ? lines.map(line => line === existing ? {...line, quantity: (Math.round((Number(line.quantity || 0) + 1) * 1e6) / 1e6).toString()} : line)
        : [...lines, {product_id: Number(row.id), quantity: '1', name: row.name, code: row.code}];
    });
  }

  async function lookup(barcode: string) {
    if (pending || !barcode || exactScan.current) return;
    exactScan.current = true; setError('');
    try {
      const matches: Row[] = await api('scan?code=' + encodeURIComponent(barcode.trim()));
      if (matches.length !== 1) throw new Error(matches.length ? 'الكود يطابق أكثر من صنف. اختَر الصنف من نتائج البحث.' : 'لم أجد صنفًا مطابقًا لهذا الكود.');
      add(matches[0]); setQuery(''); setPage(1); searchInput.current?.focus();
    } catch (e) {setError((e as Error).message)}
    finally {exactScan.current = false}
  }

  function storeHolds(snapshots: Held[]) {
    try {sessionStorage.setItem(holdsKey, JSON.stringify(snapshots));}
    catch { /* Drafts remain available until this POS page closes. */ }
    setHeld(snapshots);
  }

  function holdCart() {
    if (pending || sending.current || !cart.length || held.length >= 20) return;
    storeHolds([{id: crypto.randomUUID(), savedAt: Date.now(), warehouse, customer, cart, payments, credit, cashReceived}, ...held]);
    setCart([]); setQuoted(null); setPayments([{...blankPayment}]); setCredit(false); setCashReceived(''); setCustomer(0);
    setError(''); setHoldInfo('اتعلّقت السلة على التبويب ده. المخزون ما اتحجزش.');
    searchInput.current?.focus();
  }

  function reopenCart(item: Held) {
    if (pending || sending.current || cart.length) return;
    setWarehouse(item.warehouse); setCustomer(item.customer); setCart(item.cart); setPayments(item.payments);
    setCredit(canCredit && item.credit); setCashReceived(item.cashReceived); setQuoted(null);
    setError(''); setHoldInfo('رجعت السلة. الأسعار والتوفر بيتراجعوا من جديد.');
    storeHolds(held.filter(row => row.id !== item.id));
  }

  function dropCart(id: string) {
    if (pending || sending.current || !window.confirm('تحذف السلة المعلّقة من التبويب ده؟')) return;
    storeHolds(held.filter(row => row.id !== id)); setHoldInfo('اتحذفت السلة المعلّقة.');
  }

  async function checkout() {
    if (sending.current) return;
    let attempt = pending;
    if (!attempt) {
      if (!quote || total === null || !funded) return;
      const tender = cashOnly ? [{method: 'cash' as const, amount: quote.total}]
        : payments.flatMap((payment, index) => manualAmounts[index] && manualAmounts[index]! > 0n
          ? [{...payment, amount: currencyText(manualAmounts[index]!)}] : []);
      attempt = {key: crypto.randomUUID(), payload: {...base, payments: tender, on_credit: creditSale, quoted_total: quote.total}};
    }
    sending.current = true; setBusy(true); setError(''); setPending(attempt); writePending(storageKey, attempt);
    try {
      const result: Receipt = await post('pos/checkout', attempt.payload, {'Idempotency-Key': attempt.key});
      setReceipt(result); setPending(null); writePending(storageKey, null);
      setCart([]); setQuoted(null); setPayments([{...blankPayment}]); setCredit(false); setCashReceived('');
      onCompleted?.();
    } catch (failure) {
      const issue = failure as Error & {status?: number};
      if (issue.status === 422 || (issue.status === 409 && !issue.message.includes('مفتاح التكرار'))) {
        setPending(null); writePending(storageKey, null); setQuoted(null); setQuoteVersion(v => v + 1);
        setError(issue.message);
      } else {
        setError('لم نتأكد من نتيجة العملية. أعد المحاولة بنفس الطلب حتى لا يتكرر البيع. ' + (issue.message || ''));
      }
    } finally {sending.current = false; setBusy(false)}
  }

  const pages = Math.max(1, Math.ceil(products.total / products.page_size));
  return <section className="daftar-pos" aria-label="نقطة البيع">
    {setupError && <p className="alert error" role="alert">{setupError}</p>}
    {pending && <div className="alert pos-retry" role="status">
      <p>فيه عملية بيع في انتظار تأكيد النتيجة. إعادة المحاولة تستخدم نفس العملية، وما تسجّلهاش مرتين.</p>
      <button className="primary" disabled={busy} onClick={checkout}>{busy ? 'جارٍ التحقق…' : 'إعادة المحاولة'}</button>
    </div>}
    {error && <p className="alert error" role="alert">{error}</p>}
    <div className="pos-layout">
      <section className="card pos-catalog" aria-label="دليل الكاشير">
        <form className="pos-search" onSubmit={e => {e.preventDefault(); void lookup(query)}}>
          <input ref={searchInput} aria-label="اسم الصنف أو الباركود" placeholder="اسم الصنف أو الباركود…  /" maxLength={120}
            value={query} onChange={e => {setQuery(e.target.value); setPage(1)}} disabled={Boolean(pending)} />
          <button type="submit" className="secondary" disabled={Boolean(pending) || !query.trim()} title="إضافة بالباركود أو الكود" aria-label="إضافة بالباركود أو الكود"><Barcode size={19}/></button>
          <button type="button" className="secondary" disabled={Boolean(pending)} onClick={() => setScanner(true)} title="مسح بالكاميرا" aria-label="مسح بالكاميرا"><ScanLine size={19}/></button>
        </form>
        {productError && <p className="alert error" role="alert">{productError}</p>}
        {productBusy && <p className="muted" role="status">جارٍ البحث…</p>}
        <div className="pos-products" aria-busy={productBusy}>{products.items.map(row => <button key={row.id} className="pos-product"
          disabled={Boolean(pending) || Number(row.data?.retail_price || 0) <= 0} onClick={() => add(row)}>
          <span>{row.name}</span><small dir="ltr">{row.code}</small>
          <strong>{Number(row.data?.retail_price || 0) > 0 ? fm(row.data.retail_price) : 'سعر التجزئة غير مضبوط'}</strong>
        </button>)}</div>
        {!products.items.length && !productBusy && !productError && <p className="muted">مفيش أصناف مطابقة.</p>}
        {pages > 1 && <nav aria-label="صفحات الأصناف" className="pos-pages">
          <button className="secondary" aria-label="السابق" disabled={page <= 1 || productBusy} onClick={() => setPage(p => p - 1)}><ChevronRight size={16}/></button>
          <span>{page} / {pages}</span>
          <button className="secondary" aria-label="التالي" disabled={page >= pages || productBusy} onClick={() => setPage(p => p + 1)}><ChevronLeft size={16}/></button>
        </nav>}
      </section>
      <section className="card pos-register" aria-label="سلة نقطة البيع">
        <div className="pos-register-head">
          <h2>السلة <small>{cart.length} صنف</small></h2>
          <button type="button" className="secondary" disabled={!cart.length || Boolean(pending) || held.length >= 20} onClick={holdCart}>تعليق السلة</button>
        </div>
        {holdInfo && <p className="pos-hold-info muted" role="status">{holdInfo}</p>}
        {!!held.length && <details className="pos-held">
          <summary>سِلال معلّقة على التبويب ده ({held.length})</summary>
          <p className="muted">السلال المعلّقة مش حجوزات للمخزون. فضّي أو علّق السلة الحالية قبل استرجاع سلة تانية.</p>
          <ul>{held.map((item, index) => <li key={item.id}>
            <span><strong>سلة {held.length - index}</strong> · {item.cart.length} صنف · <bdi>{new Date(item.savedAt).toLocaleTimeString('ar-EG', {hour: 'numeric', minute: '2-digit'})}</bdi></span>
            <div>
              <button type="button" className="secondary" disabled={Boolean(pending) || Boolean(cart.length)} onClick={() => reopenCart(item)}>استرجاع</button>
              <button type="button" className="icon" disabled={Boolean(pending)} aria-label={'حذف السلة المعلّقة ' + (held.length - index)} onClick={() => dropCart(item.id)}><Trash2 size={16}/></button>
            </div>
          </li>)}</ul>
        </details>}
        <fieldset disabled={Boolean(pending)}>
          <div className="pos-inline">
            <Field label="مخزن البيع"><select value={warehouse} onChange={e => setWarehouse(Number(e.target.value))}>
              <option value="0">اختر مخزنًا</option>{warehouses.map(row => <option key={row.id} value={row.id}>{row.name}</option>)}
            </select></Field>
            <Field label="العميل"><select value={customer} onChange={e => {setCustomer(Number(e.target.value)); if (!Number(e.target.value)) setCredit(false)}}>
              <option value="0">عميل نقدي</option>{customers.map(row => <option key={row.id} value={row.id}>{row.name}</option>)}
            </select></Field>
          </div>
          {!cart.length && <p className="muted">امسح الباركود أو اختَر صنفًا من الدليل.</p>}
          <ul className="pos-cart">{cart.map(line => <li key={line.product_id}>
            <div><strong>{line.name}</strong><small dir="ltr">{line.code}</small></div>
            <div className="pos-quantity">
              <button className="secondary" aria-label={'تقليل كمية ' + line.name} disabled={Number(line.quantity) <= 1}
                onClick={() => setCart(lines => lines.map(x => x === line ? {...x, quantity: (Math.round((Number(x.quantity) - 1) * 1e6) / 1e6).toString()} : x))}><Minus size={14}/></button>
              <input aria-label={'كمية ' + line.name} dir="ltr" inputMode="decimal" value={line.quantity} maxLength={19}
                onChange={e => setCart(lines => lines.map(x => x === line ? {...x, quantity: e.target.value} : x))}/>
              <button className="secondary" aria-label={'زيادة كمية ' + line.name} onClick={() => add({id: line.product_id, name: line.name, code: line.code})}><Plus size={14}/></button>
              <button className="icon" aria-label={'حذف ' + line.name} onClick={() => setCart(lines => lines.filter(x => x !== line))}><Trash2 size={15}/></button>
            </div>
          </li>)}</ul>
          {!!cart.length && <>
            {quoteError && <p className="alert error" role="alert">{quoteError} <button className="text-button" onClick={() => setQuoteVersion(v => v + 1)}>إعادة المعاينة</button></p>}
            <dl className="pos-totals" aria-live="polite">
              <div><dt>الضريبة</dt><dd>{quote ? fm(quote.tax) : '—'}</dd></div>
              <div className="pos-total"><dt>الإجمالي</dt><dd>{quote ? fm(quote.total) + ' ' + quote.currency : '—'}</dd></div>
            </dl>
            {canCredit && customer > 0 && <label className="pos-credit"><input type="checkbox" checked={credit} onChange={e => setCredit(e.target.checked)}/> تسجيل الباقي آجلًا على العميل</label>}
            <div className="pos-payment-list">
              {payments.map((payment, index) => <div className="pos-payment" key={index}>
                <Field label={'وسيلة الدفع ' + (index + 1)}><select value={payment.method}
                  onChange={e => setPayments(rows => rows.map((row, i) => i === index ? {...row, method: e.target.value as Method} : row))}>
                  {Object.entries(methods).map(([method, label]) => <option key={method} value={method}>{label}</option>)}
                </select></Field>
                {cashOnly ? <Field label="النقد المستلَم (اختياري)"><input dir="ltr" inputMode="decimal" maxLength={15} value={cashReceived}
                  onChange={e => setCashReceived(e.target.value)} placeholder={quote?.total || ''}/></Field>
                  : <Field label={'المبلغ ' + (index + 1)}><input dir="ltr" inputMode="decimal" maxLength={15} value={payment.amount}
                    onChange={e => setPayments(rows => rows.map((row, i) => i === index ? {...row, amount: e.target.value} : row))}/></Field>}
                {payments.length > 1 && <button className="icon" aria-label={'حذف الدفعة ' + (index + 1)} onClick={() => setPayments(rows => rows.filter((_, i) => i !== index))}><Trash2 size={16}/></button>}
              </div>)}
            </div>
            {change !== null && <p role="status">الباقي للعميل: <strong>{fm(currencyText(change))}</strong></p>}
            {!cashOnly && total !== null && paid <= total && <p role="status">{creditSale ? 'المتبقي الآجل' : 'المتبقي للتحصيل'}: <strong>{fm(currencyText(total - paid))}</strong></p>}
            <button className="text-button" disabled={payments.length >= 8} onClick={() => setPayments(rows => {
              const initial = cashOnly ? [{...rows[0], amount: ''}] : rows;
              return [...initial, {method: 'card', amount: ''}];
            })}><Plus size={16}/> تقسيم الدفع</button>
            <p className="muted pos-note">الدفع غير النقدي بيتسجل بعد تحصيله خارج دفتر. ده مش بوابة دفع.</p>
            <button className="primary full" type="button" disabled={!funded || busy || !quote} onClick={checkout}>
              <CircleCheck size={18}/>{busy ? 'جارٍ تسجيل البيع…' : 'إتمام البيع'}
            </button>
          </>}
        </fieldset>
      </section>
    </div>
    {scanner && <Scanner onClose={() => setScanner(false)} onResult={row => {add(row); setScanner(false)}} />}
    {receipt && createPortal(<div className="pos-receipt-portal">
      <Modal title="تم تسجيل البيع" onClose={() => setReceipt(null)}>
        <div className={'pos-receipt pos-receipt-' + width} aria-label="إيصال البيع">
          <h3>{receipt.company}</h3><p>إيصال بيع</p>
          <p><bdi>{receipt.number}</bdi> · <bdi>{receipt.date}</bdi></p><p>{receipt.customer}</p>
          <table><thead><tr><th>الصنف</th><th>الكمية</th><th>الإجمالي</th></tr></thead><tbody>
            {receipt.lines.map((line, i) => <tr key={i}><td>{line.name}</td><td>{line.quantity}</td><td>{receiptAmount(line)}</td></tr>)}
          </tbody></table>
          <dl className="pos-totals">
            <div><dt>صافي البيع</dt><dd>{fm(receipt.net)}</dd></div>
            <div><dt>الضريبة</dt><dd>{fm(receipt.tax)}</dd></div>
            <div className="pos-total"><dt>الإجمالي</dt><dd>{fm(receipt.total)} {receipt.currency}</dd></div>
            {receipt.payments.map((payment, i) => <div key={i}><dt>{methods[payment.method]}</dt><dd>{fm(payment.amount)}</dd></div>)}
            <div><dt>المدفوع</dt><dd>{fm(receipt.paid)}</dd></div><div><dt>المتبقي</dt><dd>{fm(receipt.due)}</dd></div>
          </dl>
        </div>
        <div className="modal-footer"><label>عرض الورق <select value={width} onChange={e => setWidth(Number(e.target.value) as 58 | 80)}>
          <option value={58}>٥٨ مم</option><option value={80}>٨٠ مم</option>
        </select></label><button className="primary" onClick={() => window.print()}><Printer size={17}/> طباعة الإيصال</button></div>
      </Modal>
    </div>, document.body)}
  </section>
}
