import {apiFetch} from './api'
import {Dropdown} from './dropdown'
import {useEffect,useRef,useState} from 'react'
import {t} from './language'
import {ModalFrame} from './modal-frame'
import {field,emptyValue,readFields,writeFields,type Field,type Value,type FieldKind} from './cloud-document-model'

type DocumentInfo={key:string;size:number;revision:string}
type Editor={key:string;revision:string;fields:Field[];dirty:boolean;creating:boolean}
const keyShape=/^[A-Za-z0-9_-]{1,48}$/
const limit=64<<10
const pageSize=16
const byteLabel=(n:number)=>n<1024?n+' B':(n/1024).toFixed(1)+' KiB'
const errorText=(code:string)=>({
 conflict:t('This document changed. Reopen it before editing again.','Документ змінився. Відкрийте його знову перед редагуванням.'),
 missing:t('This document no longer exists.','Цього документа більше немає.'),
 invalid:t('Check the document key, size and field rules.','Перевірте ключ, розмір і правила полів.'),
 denied:t('You cannot manage documents in this collection.','Ви не можете керувати документами цієї колекції.'),
 sign_in:t('Sign in as the project owner.','Увійдіть як власник проєкту.'),
 quota:t('The storage limit of the game or the player was reached.','Досягнуто ліміту сховища гри або гравця.'),
 busy:t('Try again in a moment.','Повторіть за мить.'),
 empty_field_key:t('Enter a key for each field.','Введіть ключ для кожного поля.'),
 duplicate_key:t('Field keys must be unique within the same object.','Ключі полів у межах одного об’єкта мають бути унікальні.'),
 depth:t('This document is nested too deeply.','У документі забагато рівнів вкладеності.'),
 number:t('Enter a valid JSON number.','Введіть коректне число JSON.')
}[code]||t('Could not complete the request.','Не вдалося виконати запит.'))
const kinds=():[FieldKind,string][]=>[
 ['string',t('String','Рядок')],['number',t('Number','Число')],['boolean',t('Boolean','Логічне')],
 ['null','Null'],['object',t('Object','Об’єкт')],['array',t('Array','Масив')]
]
function ValueCell({value,change,disabled,depth}:{value:Value;change:(v:Value)=>void;disabled:boolean;depth:number}){
 const [expanded,expand]=useState(false)
 const label=t('Field value','Значення поля')
 switch(value.kind){
 case 'string':return <textarea rows={1} aria-label={label} disabled={disabled} value={value.text} onChange={e=>change({kind:'string',text:e.target.value})}/>
 case 'number':return <input aria-label={label} inputMode="decimal" spellCheck={false} disabled={disabled} value={value.text} onChange={e=>change({kind:'number',text:e.target.value})}/>
 case 'boolean':return <Dropdown label={label} disabled={disabled} value={String(value.value)}
  onChange={value=>change({kind:'boolean',value:value==='true'})} options={[{value:'true',label:'true'},{value:'false',label:'false'}]}/>
 case 'null':return <span className="cd-db-null">null</span>
 case 'object':
 case 'array':
  return <>
   <button type="button" className="dev-secondary cd-db-expand" aria-expanded={expanded} onClick={()=>expand(!expanded)}>{expanded?'▾':'▸'} {value.kind==='object'?'{ }':'[ ]'} · {value.children.length}</button>
   {expanded&&<div className="cd-db-children"><Fields rows={value.children} array={value.kind==='array'} depth={depth+1} disabled={disabled}
     change={children=>change({kind:value.kind,children})}/></div>}
  </>
 }
}
function Fields({rows,change,disabled,array=false,depth=0}:{rows:Field[];change:(v:Field[])=>void;disabled:boolean;array?:boolean;depth?:number}){
 const replace=(id:number,part:Partial<Field>)=>change(rows.map(x=>x.id===id?{...x,...part}:x))
 return <div className="cd-db-fields" role="group" aria-label={array?t('Array items','Елементи масиву'):t('Document fields','Поля документа')}>
  {rows.length>0&&<div className="cd-db-field-head" aria-hidden="true"><span>{array?t('Index','Індекс'):t('Field','Поле')}</span><span>{t('Type','Тип')}</span><span>{t('Value','Значення')}</span></div>}
  {rows.map((row,i)=><div className="cd-db-field" key={row.id}>
   {array?<span className="cd-db-index">{i}</span>:<input aria-label={t('Field key','Ключ поля')} placeholder={t('Field key','Ключ поля')} value={row.key} disabled={disabled} onChange={e=>replace(row.id,{key:e.target.value})}/>}
   <Dropdown label={t('Field type','Тип поля')} value={row.value.kind} disabled={disabled}
     onChange={value=>replace(row.id,{value:emptyValue(value as FieldKind)})} options={kinds().map(([value,label])=>({value,label}))}/>
   <div className="cd-db-value"><ValueCell key={row.value.kind} value={row.value} disabled={disabled} depth={depth} change={value=>replace(row.id,{value})}/></div>
   <button type="button" className="dev-secondary cd-db-remove" aria-label={array?t('Remove array item','Прибрати елемент масиву'):t('Remove field','Прибрати поле')} disabled={disabled} onClick={()=>change(rows.filter(x=>x.id!==row.id))}>×</button>
  </div>)}
  <button type="button" className="dev-secondary cd-db-add" disabled={disabled||depth>=31} onClick={()=>change([...rows,field('',emptyValue('string'))])}>＋ {array?t('Add item','Додати елемент'):t('Add field','Додати поле')}</button>
 </div>
}
export function DatabaseDocuments({game,realm,collection,refresh}:{game:string;realm:string;collection:string;refresh:()=>void}){
 const [rows,setRows]=useState<DocumentInfo[]>([])
 const [more,setMore]=useState(false)
 const [busy,setBusy]=useState(false)
 const [loading,setLoading]=useState(true)
 const [editor,setEditor]=useState<Editor|null>(null)
 const [error,setError]=useState('')
 const [confirm,setConfirm]=useState<'delete'|'discard'|null>(null)
 const lock=useRef(false)
 const abort=useRef(new AbortController())
 async function api(action:string,key?:string,revision?:string,documentText?:string,signal=abort.current.signal){
  const plain=JSON.stringify({environment:realm,collection,action,...(key?{key}:{}),...(revision===undefined?{}:{revision,schema:1})})
  const res=await apiFetch('/api/v1/developer/cloud-data/'+encodeURIComponent(game),{
   method:'POST',redirect:'error',signal,
   headers:{'Content-Type':'application/json','Arclet-Console-Documents':'1'},
   body:documentText===undefined?plain:plain.slice(0,-1)+',"document":'+documentText+'}'
  })
  const data=await res.json().catch(()=>({}))
  if(!res.ok)throw new Error(errorText(data.error))
  return data
 }
 async function list(after?:string,signal=abort.current.signal){
  setLoading(true);setError('')
  try{
   const {files}=await api('list',after,undefined,undefined,signal)
   if(!Array.isArray(files)||!files.every(x=>typeof x.key==='string'&&keyShape.test(x.key)&&Number.isInteger(x.size)&&x.size>0&&x.size<=limit&&typeof x.revision==='string'&&/^\d+$/.test(x.revision)))throw new Error(errorText(''))
   if(!signal.aborted){setRows(prev=>after?[...prev,...files]:files);setMore(files.length===pageSize)}
  }catch(e){if(!signal.aborted)setError(e instanceof Error?e.message:errorText(''))}
  finally{if(!signal.aborted)setLoading(false)}
 }
 useEffect(()=>{
  const controller=new AbortController();abort.current=controller;void list(undefined,controller.signal)
  return ()=>controller.abort()
 },[game,realm,collection])
 async function perform(task:()=>Promise<void>){
  if(lock.current)return
  const signal=abort.current.signal
  lock.current=true;setBusy(true);setError('')
  try{await task()}catch(e){if(!signal.aborted)setError(e instanceof Error?e.message:errorText(''))}
  finally{lock.current=false;if(!signal.aborted)setBusy(false)}
 }
 function open(row:DocumentInfo){void perform(async()=>{
  const data=await api('download',row.key)
  if(typeof data.documentText!=='string'||typeof data.revision!=='string')throw new Error(errorText(''))
  setEditor({key:row.key,revision:data.revision,fields:readFields(data.documentText),creating:false,dirty:false})
 })}
 function back(){
  if(editor?.dirty){setConfirm('discard');return}
  setError('');setEditor(null)
 }
 function save(){
  if(!editor)return
  void perform(async()=>{
   if(!keyShape.test(editor.key))throw new Error(errorText('invalid'))
   let documentText:string
   try{documentText=writeFields(editor.fields)}catch(e){throw new Error(errorText(e instanceof Error?e.message:''))}
   if(new TextEncoder().encode(documentText).length>limit)throw new Error(errorText('invalid'))
   const saved=await api('upload',editor.key,editor.revision,documentText)
   if(typeof saved.revision!=='string')throw new Error(errorText(''))
   // Keep the field editor open; the new revision protects the next save.
   setEditor({...editor,revision:saved.revision,dirty:false,creating:false})
   await list();refresh()
  })
 }
 function erase(){
  if(!editor||editor.creating)return
  void perform(async()=>{
   await api('delete',editor.key,editor.revision)
   setConfirm(null);setEditor(null);await list();refresh()
  })
 }
 return <div className="cd-db-documents">
  {error&&confirm!=='delete'&&<p role="alert">{error}</p>}
  {editor?<>
    <div className="cd-row cd-db-editor-head">
      <button type="button" className="dev-secondary" disabled={busy} onClick={back}>{t('‹ Documents','‹ Документи')}</button>
      {editor.creating?<span>{t('New document','Новий документ')}</span>:<strong>{editor.key}</strong>}
    </div>
    {editor.creating&&<label className="cd-db-doc-key">{t('Document key','Ключ документа')}<input autoComplete="off" maxLength={48} value={editor.key} disabled={busy} onChange={e=>setEditor({...editor,key:e.target.value,dirty:true})}/></label>}
    <Fields rows={editor.fields} disabled={busy} change={fields=>{setError('');setEditor({...editor,fields,dirty:true})}}/>
    <div className="cd-row cd-db-editor-actions">
      {!editor.creating?<button type="button" className="dev-secondary cd-danger" disabled={busy} onClick={()=>setConfirm('delete')}>{t('Delete document','Видалити документ')}</button>:<span/>}
      <div className="cd-realms">
       <button type="button" className="dev-secondary" disabled={busy} onClick={back}>{t('Cancel','Скасувати')}</button>
       <button type="button" className="cd-primary" disabled={busy||!keyShape.test(editor.key)||(!editor.creating&&!editor.dirty)} onClick={save}>{t('Save document','Зберегти документ')}</button>
      </div>
    </div>
  </>:<>
   <div className="cd-row cd-file-list-title">
    <small>{t('Document key','Ключ документа')}</small>
    <button type="button" className="cd-primary" disabled={busy||loading} onClick={()=>{setError('');setEditor({key:'',revision:'0',fields:[field('',emptyValue('string'))],creating:true,dirty:false})}}>{t('New document','Новий документ')}</button>
   </div>
   {loading&&<p role="status">{t('Loading documents…','Завантажуємо документи…')}</p>}
   {!loading&&!error&&!rows.length&&<p>{t('No documents yet.','Документів ще немає.')}</p>}
   <div className="cd-db-list">
    {rows.map(row=><button type="button" className="dev-secondary cd-db-doc-row" key={row.key} onClick={()=>open(row)} disabled={busy||loading}>
     <strong>{row.key}</strong><small>{byteLabel(row.size)} · rev {row.revision}</small><span aria-hidden="true">›</span></button>)}
   </div>
   {more&&<button type="button" className="dev-secondary" disabled={busy||loading} onClick={()=>void list(rows[rows.length-1]?.key)}>{t('Load more','Показати ще')}</button>}
  </>}
  <ModalFrame open={confirm!==null} className="cd-filemodal" label={confirm==='delete'?t('Delete document?','Видалити документ?'):t('Discard changes?','Скасувати зміни?')} blockDismiss={busy} onDismiss={()=>setConfirm(null)}>
   {close=><>
    <h3>{confirm==='delete'?t('Delete document?','Видалити документ?'):t('Discard changes?','Скасувати зміни?')}</h3>
    {confirm==='delete'&&<p><strong>{editor?.key}</strong> · {t('Only this document will be removed.','Буде видалено лише цей документ.')}</p>}
    {error&&confirm==='delete'&&<p role="alert">{error}</p>}
    <div className="cd-file-actions">
     <button type="button" className="dev-secondary" data-dialog-focus onClick={close} disabled={busy}>{t('Keep editing','Продовжити редагування')}</button>
     <button type="button" className="cd-delete" disabled={busy} onClick={()=>{if(confirm==='delete')erase();else{setError('');setEditor(null);close()}}}>{confirm==='delete'?t('Delete document','Видалити документ'):t('Discard changes','Відкинути зміни')}</button>
    </div>
   </>}
  </ModalFrame>
 </div>
}
