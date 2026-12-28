export type Row = Record<string, any>;
let currentTenant = '';
export function selectTenant(id:string){currentTenant=id;localStorage.setItem('daftar-tenant',id)}
export async function api(path:string, options:RequestInit={}) {
 const response=await fetch('/api/'+path,{...options,credentials:'same-origin',headers:{'Content-Type':'application/json',...(currentTenant?{'X-Tenant-ID':currentTenant}:{}),...options.headers}});
 const result=await response.json();if(!response.ok)throw Object.assign(new Error(result.error?.message||'تعذر الاتصال بالخادم'),{status:response.status});return result.data??result;
}
export function post(path:string,data:unknown,headers:Record<string,string>={}){return api(path,{method:'POST',body:JSON.stringify(data),headers})}
export async function download(path:string,name:string){const r=await fetch('/api/'+path,{headers:{'X-Tenant-ID':currentTenant}});if(!r.ok)throw new Error('تعذر تصدير البيانات');const url=URL.createObjectURL(await r.blob());const a=document.createElement('a');a.href=url;a.download=name;a.click();setTimeout(()=>URL.revokeObjectURL(url),1000)}
export const today=()=>new Intl.DateTimeFormat('en-CA',{year:'numeric',month:'2-digit',day:'2-digit',timeZone:'Africa/Cairo'}).format(new Date());
export const formatMoney=(v:unknown)=>new Intl.NumberFormat('ar-EG',{minimumFractionDigits:2,maximumFractionDigits:2}).format(Number(v||0));
export const formatQty=(v:unknown)=>new Intl.NumberFormat('ar-EG',{maximumFractionDigits:6}).format(Number(v||0));
export class ScanGate {private last='';private at=0;accept(code:string,now=Date.now()){if(code===this.last&&now-this.at<1600)return false;this.last=code;this.at=now;return true}}
export const labels:Record<string,string>={id:'الرقم',number:'رقم المستند',name:'الاسم',code:'الكود',date:'التاريخ',kind:'النوع',status:'الحالة',total:'الإجمالي',paid:'المدفوع',credited:'مرتجعات',quantity:'الكمية',value:'القيمة',balance:'الرصيد',account:'الحساب',debit:'مدين',credit:'دائن',warehouse:'المخزن',product_id:'رقم الصنف',warehouse_id:'رقم المخزن',party_id:'رقم الطرف',average_cost:'متوسط التكلفة',reorder_level:'حد الطلب',result:'النتيجة',days_overdue:'أيام التأخير',outstanding:'المتبقي',due_date:'الاستحقاق',action:'الإجراء',created_at:'التاريخ',topic:'التكامل',last_error:'آخر رسالة',attempts:'المحاولات',role:'الصلاحية',email:'البريد',inventory_value:'قيمة المخزون',inventory_ledger:'حساب المخزون',ledger_difference:'فرق الميزان'};
export const kinds:Record<string,string>={sale:'فاتورة بيع',sale_return:'مرتجع بيع',purchase_order:'أمر شراء',receipt:'استلام بضاعة',bill:'فاتورة مورد',purchase:'شراء مباشر',purchase_return:'مرتجع شراء',payment_in:'سند قبض',payment_out:'سند صرف',refund:'رد نقدي لعميل',expense:'مصروف',opening:'رصيد مخزون افتتاحي',adjustment:'تسوية مخزون',transfer:'تحويل مخزون',transfer_receive:'استلام تحويل',journal:'قيد يومية'};
export const states:Record<string,string>={draft:'مسودة',posted:'مرحل',cancelled:'ملغي',not_configured:'غير مهيأ',trial:'فترة تجربة',active:'نشط',expired:'منتهي',grace:'مهلة تجديد',suspended:'معلق',counting:'جارٍ العد',approved:'معتمد'};
