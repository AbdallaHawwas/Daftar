import React, { useEffect, useState } from 'react';
import { Receipt, Wallet, Users, BarChart3, Plus, ShoppingCart, ScanLine, ShieldCheck, ChevronLeft, Package } from 'lucide-react';
import { api, formatMoney as fm, formatQty as fq, type Row } from './api';
import { Empty, Table } from './ui';

type Measures = { sales: string; collections: string; sale_count: number; gross_profit?: string };
type Day = Measures & { date: string };
type DashboardData = Pick<Measures, 'sales' | 'collections' | 'gross_profit'> & {
  today: Day;
  yesterday: Day;
  change: Measures;
  receivables: string;
  payables: string;
  series: Array<{ date: string; sales: string; collections: string }>;
};
type Props = { refresh: number; onNew: (kind: string) => void; onScan: () => void; canCost: boolean; onError: (message: string) => void };

const shortDay = new Intl.DateTimeFormat('ar-EG', { day: 'numeric', month: 'short', timeZone: 'UTC' });
const dayLabel = (value: string) => shortDay.format(new Date(value.slice(0, 10) + 'T00:00:00Z'));

export default function Dashboard({ refresh, onNew, onScan, canCost, onError }: Props) {
  const [data, setData] = useState<DashboardData | null>(null);
  const [docs, setDocs] = useState<Row[]>([]);
  const [stock, setStock] = useState<Row[]>([]);

  useEffect(() => {
    let active = true;
    Promise.all([api('reports/dashboard'), api('documents?kind=sale'), api('reports/stock')])
      .then(([d, docs, stock]) => {
        if (active) { setData(d); setDocs(docs); setStock(stock); }
      }).catch(error => { if (active) onError(error.message); });
    return () => { active = false; };
  }, [refresh, onError]);

  if (!data) return <div className="skeleton-grid">{[1, 2, 3, 4].map(i => <div className="skeleton" key={i} />)}</div>;

  const today = data.today;
  const yesterday = data.yesterday;
  const change = data.change;
  const daily = [
    { label: 'صافي المبيعات', key: 'sales', Icon: Receipt, color: 'blue' },
    { label: 'تحصيلات العملاء', key: 'collections', Icon: Wallet, color: 'green' },
    { label: 'فواتير البيع', key: 'sale_count', Icon: Receipt, color: 'orange' },
    { label: 'مجمل الربح', key: 'gross_profit', Icon: BarChart3, color: 'violet' },
  ] as const;
  const cumulative = [
    ['صافي المبيعات', data.sales, Receipt, 'blue'],
    ['إجمالي التحصيلات', data.collections, Wallet, 'green'],
    ['مستحقات العملاء', data.receivables, Users, 'orange'],
    [canCost ? 'مجمل الربح' : 'مستحقات الموردين', canCost ? data.gross_profit : data.payables, BarChart3, 'violet'],
  ] as const;
  const quick = [['sale', 'فاتورة بيع', Receipt], ['payment_in', 'تسجيل تحصيل', Wallet], ['purchase', 'شراء بضاعة', ShoppingCart], ['scan', 'مسح منتج', ScanLine]] as const;
  const series = (data.series || []).slice(-14);
  const maximum = Math.max(1, ...series.map(row => Math.max(Number(row.sales), Number(row.collections))));
  const low = stock.filter(row => Number(row.quantity) <= Number(row.reorder_level || 0) && Number(row.warehouse_id) !== 0);

  return <>
    {today && yesterday && change && <>
      <div className="card-head"><div>
        <h2>أرقام اليوم</h2>
        <p>حسب توقيت الشركة · {dayLabel(today.date)} · مقارنة بـ{dayLabel(yesterday.date)}</p>
      </div></div>
      <div className="kpi-grid">
        {daily.filter(card => canCost || card.key !== 'gross_profit').map(({ label, key, Icon, color }) => {
          const count = key === 'sale_count';
          const format = count ? fq : fm;
          const value = change[key] ?? 0;
          const diff = (Number(value) > 0 ? '+' : '') + format(value);
          return <section className="card kpi" key={key}>
            <div><span>{label}</span><span className={'kpi-icon ' + color}><Icon size={20} /></span></div>
            <strong>{format(today[key])}{!count && <small>ج.م</small>}</strong>
            <p>أمس: {format(yesterday[key])} <span>الفرق: {diff}</span></p>
          </section>;
        })}
      </div>
    </>}
    <div className="card-head"><div><h2>ملخص تراكمي</h2><p>من بداية التشغيل لليوم</p></div></div>
    <div className="kpi-grid">
      {cumulative.map(([label, value, Icon, color]) => <section className="card kpi" key={label}>
        <div><span>{label}</span><span className={'kpi-icon ' + color}><Icon size={20} /></span></div>
        <strong>{fm(value)}<small>ج.م</small></strong><p>من بداية التشغيل <span>حتى اليوم</span></p>
      </section>)}
    </div>
    <div className="dashboard-grid">
      <section className="card chart-card">
        <div className="card-head"><div><h2>حركة المبيعات والتحصيلات</h2><p>آخر 14 يوم نشاط مسجل</p></div>
          <div className="legend"><span><i />المبيعات</span><span><i />التحصيلات</span></div>
        </div>
        {series.length ? <div className="chart">
          <div className="chart-grid">{[1, .75, .5, .25, 0].map(value => <div key={value}><span>{fq(maximum * value)}</span><i /></div>)}</div>
          <div className="bars">{series.map(row => <div className="bar-group" key={row.date}>
            <div><span style={{ height: Math.max(2, Number(row.sales) / maximum * 180) }} title={'المبيعات ' + fm(row.sales)} />
              <span style={{ height: Math.max(2, Number(row.collections) / maximum * 180) }} title={'التحصيل ' + fm(row.collections)} /></div>
            <small>{dayLabel(row.date)}</small>
          </div>)}</div>
        </div> : <Empty text="أرقامك تبدأ من أول عملية" detail="بعد ترحيل المبيعات والتحصيلات، هتظهر حركة أعمالك هنا." action={<button className="secondary" onClick={() => onNew('sale')}>إنشاء أول فاتورة</button>} />}
      </section>
      <section className="card quick-card">
        <div className="card-head"><div><h2>وصول سريع</h2><p>أكتر خطوات يومك استخدامًا</p></div><span className="soft-icon"><Plus size={20} /></span></div>
        <div className="quick-grid">{quick.map(([id, label, Icon]) => <button key={id} onClick={() => id === 'scan' ? onScan() : onNew(id)}><span><Icon size={23} /></span>{label}</button>)}</div>
        <div className="quick-tip"><ShieldCheck size={19} /><p>الترحيل يحدّث الحسابات والمخزون مع بعض، في عملية واحدة.</p></div>
      </section>
    </div>
    <div className="dashboard-grid bottom">
      <section className="card">
        <div className="card-head"><div><h2>آخر فواتير البيع</h2><p>تابع حالة كل عملية بسهولة</p></div><a href="#sales" className="text-button">كل الفواتير <ChevronLeft size={15} /></a></div>
        <Table rows={docs.slice(0, 5).map(doc => ({ ...doc, name: doc.data?.party_name || 'عميل', total: fm(doc.total) + ' ج.م', date: doc.date.slice(0, 10) }))} columns={['number', 'name', 'date', 'total', 'status']} />
      </section>
      <section className="card">
        <div className="card-head"><div><h2>تنبيهات المخزون</h2><p>منتجات وصلت لحد إعادة الطلب</p></div><span className="count-badge">{low.length}</span></div>
        {low.length ? <div className="stock-alerts">{low.slice(0, 4).map((row, i) => <div key={i}>
          <span className="product-icon"><Package size={19} /></span><div><strong>{row.name}</strong><small>{row.warehouse}</small></div><span className="badge warning">{fq(row.quantity)} متبقي</span>
        </div>)}</div> : <Empty text="مخزونك تحت المتابعة" detail="اضبط حد إعادة الطلب لكل منتج لإظهار التنبيهات." />}
        <a className="card-link" href="#inventory">إدارة المخزون <ChevronLeft size={15} /></a>
      </section>
    </div>
  </>;
}
