import {useEffect,useRef,type ReactNode} from 'react';
import {X,Search,Inbox} from 'lucide-react';
import {labels,kinds,states,type Row} from './api';
export function Modal({title,onClose,children,wide=false}:{title:string;onClose:()=>void;children:ReactNode;wide?:boolean}){
 const ref=useRef<HTMLDivElement>(null),close=useRef(onClose);
 close.current=onClose;
 useEffect(()=>{
   const before=document.activeElement as HTMLElement|null;
   const el=ref.current;
   el?.querySelector<HTMLElement>('input:not([disabled]),select:not([disabled]),button:not([disabled])')?.focus();
   const handler=(event:KeyboardEvent)=>{
     if(!el||Array.from(document.querySelectorAll('[data-daftar-modal]')).at(-1)!==el)return;
     if(event.key==='Escape'){event.preventDefault();event.stopImmediatePropagation();close.current();return;}
     if(event.key!=='Tab')return;
     const items=Array.from(el.querySelectorAll<HTMLElement>('input:not([disabled]),select:not([disabled]),button:not([disabled]),textarea:not([disabled]),a[href]'))
       .filter(item=>item.closest('[data-daftar-modal]')===el);
     const first=items[0],last=items.at(-1);
     if(event.shiftKey&&document.activeElement===first){event.preventDefault();last?.focus();}
     else if(!event.shiftKey&&document.activeElement===last){event.preventDefault();first?.focus();}
   };
   document.addEventListener('keydown',handler);
   return()=>{document.removeEventListener('keydown',handler);if(before?.isConnected)before.focus();};
 },[]);
 return <div className="overlay" onMouseDown={e=>{if(e.target===e.currentTarget)onClose()}}>
   <div ref={ref} data-daftar-modal className={'modal '+(wide?'wide':'')} role="dialog" aria-modal="true" aria-label={title}>
     <div className="modal-head"><h2>{title}</h2><button type="button" className="icon" onClick={onClose} aria-label="إغلاق"><X size={20}/></button></div>
     {children}
   </div>
 </div>
}
export function Field({label,children,hint}:{label:string;children:ReactNode;hint?:string}){return <label className="field"><span>{label}</span>{children}{hint&&<small>{hint}</small>}</label>}
export function Empty({text='لا توجد بيانات بعد',detail='ابدأ بإضافة أول سجل ليظهر هنا.',action}:{text?:string;detail?:string;action?:ReactNode}){return <div className="empty"><span className="empty-icon"><Inbox size={28}/></span><h3>{text}</h3><p>{detail}</p>{action}</div>}
export function Status({value}:{value:string}){return <span className={'badge '+value}>{states[value]||value}</span>}
export function SearchBox({value,onChange,placeholder='ابحث بالاسم أو الكود…',maxLength}:{value:string;onChange:(s:string)=>void;placeholder?:string;maxLength?:number}){return <div className="search"><Search size={18}/><input aria-label={placeholder} placeholder={placeholder} maxLength={maxLength} value={value} onChange={e=>onChange(e.target.value)}/></div>}
export function Table({rows,columns,actions}:{rows:Row[];columns?:string[];actions?:(r:Row)=>ReactNode}){if(!rows.length)return <Empty/>;const keys=columns||Object.keys(rows[0]).filter(k=>!['data','detail','tenant_id','document_id'].includes(k));return <div className="table-wrap"><table><thead><tr>{keys.map(k=><th key={k}>{labels[k]||k}</th>)}{actions&&<th>إجراءات</th>}</tr></thead><tbody>{rows.map((r,i)=><tr key={r.id??i}>{keys.map(k=><td key={k}>{k==='status'?<Status value={r[k]}/>:k==='kind'?kinds[r[k]]||r[k]:typeof r[k]==='object'?JSON.stringify(r[k]):String(r[k]??'—')}</td>)}{actions&&<td><div className="row-actions">{actions(r)}</div></td>}</tr>)}</tbody></table></div>}
