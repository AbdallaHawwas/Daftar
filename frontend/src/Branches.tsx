import {useEffect,useMemo,useState,type FormEvent} from 'react';
import {Building2,PackagePlus,Pencil,Warehouse} from 'lucide-react';
import {api,type Row} from './api';
import {Empty,Field,Modal,Status} from './ui';
import './branches.css';

type ResourceKind = 'branches'|'warehouses';
type Resource = {
  id:number;kind:ResourceKind;code:string;name:string;active:boolean;data:Record<string,unknown>;
};
type Edit = {kind:ResourceKind;item?:Resource};
type BranchProps = {
  refresh:number;canEdit:boolean;onChanged:()=>void;notify:(message:string)=>void;
};

const branchOf=(warehouse:Resource)=>Number(warehouse.data?.branch_id||0);

export default function Branches({refresh,canEdit,onChanged,notify}:BranchProps) {
  const [branches,setBranches]=useState<Resource[]>([]);
  const [warehouses,setWarehouses]=useState<Resource[]>([]);
  const [edit,setEdit]=useState<Edit|null>(null);
  const [scope,setScope]=useState('all');
  const [loading,setLoading]=useState(true);
  const [busy,setBusy]=useState(false);
  const [loadError,setLoadError]=useState('');
  const [formError,setFormError]=useState('');

  useEffect(()=>{
    let current=true;
    setLoading(true);
    setLoadError('');
    Promise.all([api('resources/branches'),api('resources/warehouses')]).then(([nextBranches,nextWarehouses]:Row[])=>{
      if(current){
        setBranches(Array.isArray(nextBranches)?nextBranches as Resource[]:[]);
        setWarehouses(Array.isArray(nextWarehouses)?nextWarehouses as Resource[]:[]);
      }
    }).catch((problem:unknown)=>{
      if(current)setLoadError(problem instanceof Error?problem.message:'تعذر تحميل الفروع والمخازن.');
    }).finally(()=>{if(current)setLoading(false)});
    return ()=>{current=false};
  },[refresh]);

  const branchMap=useMemo(()=>new Map(branches.map(branch=>[branch.id,branch])),[branches]);
  const byBranch=useMemo(()=>warehouses.reduce((result,warehouse)=>{
    const id=branchOf(warehouse);
    result.set(id,(result.get(id)||0)+1);
    return result;
  },new Map<number,number>()),[warehouses]);
  const activeBranches=branches.filter(branch=>branch.active);
  const visibleWarehouses=scope==='all'?warehouses:warehouses.filter(warehouse=>
    scope==='unassigned'?!branchMap.has(branchOf(warehouse)):String(branchOf(warehouse))===scope);
  const start=(kind:ResourceKind,item?:Resource)=>{setFormError('');setEdit({kind,item});};

  async function save(event:FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if(!edit||busy||!canEdit)return;
    setBusy(true);
    setFormError('');
    const data=new FormData(event.currentTarget);
    const branch=String(data.get('branch_id')||'');
    const extra={...(edit.item?.data||{})};
    if(edit.kind==='warehouses'&&branch)extra.branch_id=Number(branch);
    const payload={
      name:String(data.get('name')||'').trim(),
      code:String(data.get('code')||'').trim(),
      active:data.get('active')==='on',
      data:extra,
    };
    try{
      await api('resources/'+edit.kind+(edit.item?'/'+edit.item.id:''),{
        method:edit.item?'PUT':'POST',body:JSON.stringify(payload),
      });
      setEdit(null);
      notify(edit.kind==='branches'?'تم حفظ الفرع':'تم حفظ المخزن');
      onChanged();
    }catch(problem){
      setFormError(problem instanceof Error?problem.message:'تعذر حفظ البيانات.');
    }finally{
      setBusy(false);
    }
  }

  const oldBranchID=edit?.kind==='warehouses'&&edit.item?branchOf(edit.item):0;
  const oldBranch=branchMap.get(oldBranchID);

  return <div className="daftar-branches">
    {loadError&&<p className="alert error" role="alert">{loadError}</p>}
    {loading?<p className="muted" role="status">جارٍ تحميل الفروع والمخازن…</p>:<>
      <section className="card daftar-branch-panel" aria-labelledby="daftar-branches-heading">
        <div className="daftar-branch-toolbar">
          <div><h2 id="daftar-branches-heading"><Building2 size={20} aria-hidden="true"/> الفروع</h2>
            <p className="muted">اعرض الفروع وحدّث حالتها. انقل المخازن النشطة قبل إيقاف أي فرع.</p></div>
          {canEdit&&<button className="primary" onClick={()=>start('branches')}><PackagePlus size={17} aria-hidden="true"/> فرع جديد</button>}
        </div>
        {branches.length?<div className="table-wrap"><table>
          <thead><tr><th>الكود</th><th>الفرع</th><th>الحالة</th><th>المخازن المرتبطة</th>{canEdit&&<th>إجراءات</th>}</tr></thead>
          <tbody>{branches.map(branch=><tr key={branch.id}>
            <td>{branch.code}</td><td>{branch.name}</td>
            <td>{branch.active?<Status value="active"/>:<span className="badge">موقوف</span>}</td>
            <td><button type="button" className="text-button" onClick={()=>setScope(String(branch.id))}>{byBranch.get(branch.id)||0} مخزن</button></td>
            {canEdit&&<td><button type="button" className="icon" title="تعديل الفرع" aria-label={'تعديل فرع '+branch.name} onClick={()=>start('branches',branch)}><Pencil size={17}/></button></td>}
          </tr>)}</tbody>
        </table></div>:<Empty text="لا توجد فروع" detail="أنشئ أول فرع لتجميع مخازن نشاطك."/>}
      </section>

      <section className="card daftar-branch-panel" aria-labelledby="daftar-branch-warehouses-heading">
        <div className="daftar-branch-toolbar">
          <div><h2 id="daftar-branch-warehouses-heading"><Warehouse size={20} aria-hidden="true"/> المخازن حسب الفرع</h2>
            <p className="muted">تغيير الفرع لا ينقل البضاعة ولا يغيّر أرصدة المخزون.</p></div>
          <div className="daftar-branch-actions">
            <select aria-label="تصفية المخازن حسب الفرع" value={scope} onChange={event=>setScope(event.target.value)}>
              <option value="all">كل الفروع</option><option value="unassigned">غير مرتبطة بفرع</option>
              {branches.map(branch=><option key={branch.id} value={branch.id}>{branch.name}</option>)}
            </select>
            {canEdit&&<button className="primary" onClick={()=>start('warehouses')}><PackagePlus size={17} aria-hidden="true"/> مخزن جديد</button>}
          </div>
        </div>
        {visibleWarehouses.length?<div className="table-wrap"><table>
          <thead><tr><th>الكود</th><th>المخزن</th><th>الفرع</th><th>الحالة</th>{canEdit&&<th>إجراءات</th>}</tr></thead>
          <tbody>{visibleWarehouses.map(warehouse=><tr key={warehouse.id}>
            <td>{warehouse.code}</td><td>{warehouse.name}</td><td>{branchMap.get(branchOf(warehouse))?.name||'غير مرتبط'}</td>
            <td>{warehouse.active?<Status value="active"/>:<span className="badge">موقوف</span>}</td>
            {canEdit&&<td><button type="button" className="icon" title="تعديل المخزن أو فرعه" aria-label={'تعديل مخزن '+warehouse.name} onClick={()=>start('warehouses',warehouse)}><Pencil size={17}/></button></td>}
          </tr>)}</tbody>
        </table></div>:<Empty text="لا توجد مخازن في الاختيار الحالي" detail="اختر فرعًا آخر أو اعرض كل المخازن."/>}
      </section>
    </>}

    {edit&&canEdit&&<Modal title={edit.kind==='branches'?(edit.item?'تعديل فرع':'فرع جديد'):(edit.item?'تعديل مخزن':'مخزن جديد')} onClose={()=>{if(!busy)setEdit(null)}}>
      <form onSubmit={save}>
        <div className="form-grid">
          <Field label="الكود"><input name="code" required maxLength={100} defaultValue={edit.item?.code}/></Field>
          <Field label="الاسم"><input name="name" required maxLength={190} defaultValue={edit.item?.name}/></Field>
          {edit.kind==='warehouses'&&<Field label="الفرع" hint={edit.item?'اختيار فرع آخر يغيّر التصنيف الإداري فقط.':'لو ما اخترتش فرعًا، دفتر يستخدم الفرع الرئيسي النشط إن وُجد.'}>
            <select name="branch_id" defaultValue={oldBranchID||''}>
              {!oldBranchID&&<option value="">{edit.item?'بدون تغيير (غير مرتبط)':'الفرع الرئيسي تلقائيًا'}</option>}
              {oldBranchID&&!oldBranch?.active&&<option value={oldBranchID}>{oldBranch?.name||'الفرع الحالي'} (احتفظ بالربط الحالي)</option>}
              {activeBranches.map(branch=><option key={branch.id} value={branch.id}>{branch.name}</option>)}
            </select>
          </Field>}
          <label className="daftar-branch-active"><input name="active" type="checkbox" defaultChecked={edit.item?.active??true}/> نشط</label>
        </div>
        {formError&&<p className="alert error" role="alert">{formError}</p>}
        <div className="modal-footer"><button type="submit" className="primary" disabled={busy}>{busy?'جارٍ الحفظ…':'حفظ'}</button></div>
      </form>
    </Modal>}
  </div>;
}
