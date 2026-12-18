import {useEffect,useRef,useState} from 'react'
import {ModalFrame} from './modal-frame'
import {t} from './language'

type FileInfo={key:string;size:number;type:string;schema:number;revision:string}
type FileCmd={action:'list';key?:string}|{action:'download';key:string}|{action:'upload';key:string;revision:string;schema:number;bytes?:string;document?:string}|{action:'delete';key:string;revision:string;schema:number}
const mib=1<<20
const limit=8*mib
const maxDocument=64<<10
const keyShape=/^[A-Za-z0-9_-]{1,48}$/
const size=(n:number)=>n<1024?n+' B':n<mib?(n/1024).toFixed(1)+' KiB':(n/mib).toFixed(1)+' MiB'
const failure=(code:string)=>({
 conflict:t('This file changed. Refresh and retry.','Файл змінився. Оновіть список і повторіть.'),
 denied:t('You cannot manage files in this collection.','Ви не можете керувати файлами цієї колекції.'),
 sign_in:t('Sign in as the project owner.','Увійдіть як власник проєкту.'),
 missing:t('This file is no longer available.','Цей файл більше недоступний.'),
 quota:t('The collection or owner limit was reached.','Досягнуто ліміту колекції або власника.'),
 busy:t('Storage is busy. Wait a moment and retry.','Сховище зайняте. Зачекайте й повторіть.'),
 content:t('File content was rejected.','Вміст файлу не пройшов перевірку.'),
 invalid:t('Check the file key, size and collection rules.','Перевірте ключ, розмір і правила колекції.')
}[code]||t('Could not complete the request.','Не вдалося виконати запит.'))
const textType=(type:string)=>type==='text/plain'
const fileCount=(n:number)=>n+' '+t(n===1?'file':'files',n%10===1&&n%100!==11?'файл':n%10>=2&&n%10<=4&&!(n%100>=12&&n%100<=14)?'файли':'файлів')
const suffix=(type:string)=>({'text/plain':'.txt','image/png':'.png','image/jpeg':'.jpg','image/webp':'.webp','image/gif':'.gif','audio/wave':'.wav','audio/mpeg':'.mp3','application/ogg':'.ogg'}[type]||'')
async function toBase64(file:Blob){
 const a=new Uint8Array(await file.arrayBuffer());let raw=''
 for(let i=0;i<a.length;i+=0x4000)raw+=String.fromCharCode(...a.subarray(i,i+0x4000))
 return btoa(raw)
}
const fromBase64=(raw:string)=>Uint8Array.from(atob(raw),c=>c.charCodeAt(0))
type Mode={kind:'upload'}|{kind:'edit'|'delete';item:FileInfo}
export function FileObjects({game,realm,collection,schema,refresh,documents=false}:{game:string;realm:string;collection:string;schema:number;refresh:()=>void;documents?:boolean}){
 const [files,setFiles]=useState<FileInfo[]>([])
 const [mode,setMode]=useState<Mode|null>(null)
 const [key,setKey]=useState('')
 const [replacement,setReplacement]=useState<File|null>(null)
 const [original,setOriginal]=useState<string|null>(null)
 const [body,setBody]=useState('')
 const [busy,setBusy]=useState(false)
 const [loading,setLoading]=useState(true)
 const [more,setMore]=useState(false)
 const [error,setError]=useState('')
 const [modalError,setModalError]=useState('')
 const [notice,setNotice]=useState('')
 const abort=useRef(new AbortController())
 const locked=useRef(false)
 async function api(cmd:FileCmd,signal=abort.current.signal){
  const {document,...fields}=cmd.action==='upload'?cmd:{...cmd,document:undefined}
  const payload=JSON.stringify({environment:realm,collection,...fields})
  const res=await fetch('/api/v1/developer/cloud-data/'+encodeURIComponent(game),{
   method:'POST',credentials:'same-origin',redirect:'error',signal,
   headers:{'Content-Type':'application/json',[documents?'Arclet-Console-Documents':'Arclet-Console-Files']:'1'},
   body:document===undefined?payload:payload.slice(0,-1)+',"document":'+document+'}'
  })
  const data=await res.json().catch(()=>({}))
  if(!res.ok)throw new Error(failure(data.error))
  return data
 }
 async function list(signal=abort.current.signal,after?:string) {
  setLoading(true);setError('')
  try{
   const {files:rows}=await api(after?{action:'list',key:after}:{action:'list'},signal)
   if(!Array.isArray(rows)||!rows.every(f=>keyShape.test(f.key)&&typeof f.type==='string'&&Number.isInteger(f.size)&&f.size>0&&f.size<=limit&&f.schema===1&&/^\d+$/.test(f.revision))) throw new Error(failure(''))
   if(!signal.aborted){setFiles(prev=>after?[...prev,...rows]:rows);setMore(documents&&rows.length===16)}
  }catch(e){if(!signal.aborted)setError(e instanceof Error?e.message:failure(''))}
  finally{if(!signal.aborted)setLoading(false)}
 }
 useEffect(()=>{
  const controller=new AbortController();abort.current=controller;void list(controller.signal)
  return ()=>controller.abort()
 },[game,realm,collection])

 async function perform(task:()=>Promise<void>,inModal=false){
  if(locked.current)return
  const signal=abort.current.signal
  locked.current=true;setBusy(true);setNotice('')
  if(inModal)setModalError('');else setError('')
  try{await task()}catch(e){
   if(!signal.aborted)(inModal?setModalError:setError)(e instanceof Error?e.message:failure(''))
  }finally{locked.current=false;if(!signal.aborted)setBusy(false)}
 }
 function open(m:Mode){
  setKey('');setReplacement(null);setOriginal(null);setBody(documents&&m.kind==='upload'?'{}':'');setModalError('');setMode(m)
  if(m.kind!=='edit'||(!documents&&!textType(m.item.type)))return
  const item=m.item
  void perform(async()=>{
   const r=await api({action:'download',key:item.key})
   if(r.revision!==item.revision)throw new Error(failure('conflict'))
   try{const b=documents?r.documentText:new TextDecoder('utf-8',{fatal:true}).decode(fromBase64(r.bytes));if(typeof b!=='string')throw Error();setBody(b);setOriginal(b)}
   catch{setOriginal(null)}
  },true)
 }
 async function download(item:FileInfo){
  await perform(async()=>{
   const r=await api({action:'download',key:item.key})
   if(r.revision!==item.revision)throw new Error(failure('conflict'))
   const url=URL.createObjectURL(new Blob([documents?r.documentText:fromBase64(r.bytes)],{type:'application/octet-stream'}))
   const a=document.createElement('a');a.href=url;a.download=item.key+(documents?'.json':suffix(item.type));a.click()
   setTimeout(()=>URL.revokeObjectURL(url),1000)
  })
 }
 function selectFile(file:File|null){
  setReplacement(file)
  if(file&&mode?.kind==='upload'&&!key)setKey(file.name.replace(/\.[^.]+$/,'').replace(/[^A-Za-z0-9_-]/g,'-').slice(0,48))
 }
 function submit(){
  if(!mode)return
  void perform(async()=>{
   if(mode.kind==='delete')await api({action:'delete',key:mode.item.key,schema:mode.item.schema,revision:mode.item.revision})
   else if(documents){
    const name=mode.kind==='upload'?key:mode.item.key
    const raw=body.trim()
    let parsed:unknown
    try{parsed=JSON.parse(raw)}catch{throw new Error(t('Enter a JSON object.','Введіть JSON-об’єкт.'))}
    if(!parsed||typeof parsed!=='object'||Array.isArray(parsed)||new TextEncoder().encode(raw).length>maxDocument||!keyShape.test(name))throw new Error(failure('invalid'))
    await api({action:'upload',key:name,schema:mode.kind==='upload'?schema:mode.item.schema,
     revision:mode.kind==='upload'?'0':mode.item.revision,document:raw})
   }else {
    const blob=replacement??(mode.kind==='edit'&&original!==null&&original!==body?new Blob([body]):null)
    const name=mode.kind==='upload'?key:mode.item.key
    if(!blob||blob.size<1||blob.size>limit||!keyShape.test(name))throw new Error(failure('invalid'))
    await api({action:'upload',key:name,schema:mode.kind==='upload'?schema:mode.item.schema,
     revision:mode.kind==='upload'?'0':mode.item.revision,bytes:await toBase64(blob)})
   }
   setMode(null)
   setNotice(documents?(mode.kind==='delete'?t('Document deleted.','Документ видалено.'):t('Document saved.','Документ збережено.')):(mode.kind==='delete'?t('File deleted.','Файл видалено.'):t('File saved.','Файл збережено.')))
   await list();refresh()
  },true)
 }
 return <div className="cd-fileobjects">
  <div className="cd-row cd-file-list-title"><small>{documents?t('Documents','Документи'):(loading?t('Files','Файли'):fileCount(files.length))}</small>
   <button type="button" className="cd-primary" onClick={()=>open({kind:'upload'})} disabled={busy||loading}>{documents?t('New document','Новий документ'):t('Upload','Завантажити')}</button></div>
  {loading&&<p role="status">{documents?t('Loading documents…','Завантажуємо документи…'):t('Loading files…','Завантажуємо файли…')}</p>}
  {error&&<div role="alert">{error} <button type="button" className="dev-secondary" disabled={busy||loading} onClick={()=>void list()}>{t('Refresh','Оновити')}</button></div>}
  {notice&&<p role="status">{notice}</p>}
  {!error&&!loading&&!files.length&&<p>{documents?t('No documents yet. Create the first one.','Документів ще немає. Створіть перший.'):t('No files yet. Upload one to get started.','Файлів ще немає. Завантажте перший.')}</p>}
  {files.map(item=><div className="cd-file-entry" key={item.key}><div><strong>{item.key}</strong><small>{size(item.size)} · {item.type} · rev {item.revision}</small></div>
   <div className="cd-file-actions">
    <button type="button" className="dev-secondary" disabled={busy||loading} onClick={()=>void download(item)}>{t('Download','Скачати')}</button>
    <button type="button" className="dev-secondary" disabled={busy||loading} onClick={()=>open({kind:'edit',item})}>{t('Edit','Редагувати')}</button>
    <button type="button" className="dev-secondary cd-danger" disabled={busy||loading} onClick={()=>open({kind:'delete',item})}>{t('Delete','Видалити')}</button>
   </div></div>)}
  {more&&<button type="button" className="dev-secondary" disabled={busy||loading} onClick={()=>void list(abort.current.signal,files.at(-1)?.key)}>{t('Load more','Показати ще')}</button>}
  <ModalFrame open={mode!==null} className="cd-filemodal" label={documents?t('Manage document','Керування документом'):t('Manage file','Керування файлом')} blockDismiss={busy} onDismiss={()=>setMode(null)}>
   {close=><>
    <h3>{documents?(mode?.kind==='delete'?t('Delete document?','Видалити документ?'):mode?.kind==='edit'?t('Edit document','Редагувати документ'):t('New document','Новий документ')):(mode?.kind==='delete'?t('Delete file?','Видалити файл?'):mode?.kind==='edit'?t('Edit file','Редагувати файл'):t('Upload file','Завантажити файл'))}</h3>
    <p>{realm} / {collection}{mode&&mode.kind!=='upload'?' / '+mode.item.key:''}</p>
    {mode?.kind==='delete'?<p>{t('This permanently deletes this revision.','Цю ревізію буде остаточно видалено.')}</p>:<>
     {mode?.kind==='upload'&&<label>{documents?t('Document key','Ключ документа'):t('File key','Ключ файлу')} <input maxLength={48} autoComplete="off" disabled={busy} value={key} onChange={e=>setKey(e.target.value)}/><small>{t('Letters, digits, _ or -. The key is how the game finds the file.','Літери, цифри, _ або -. За цим ключем гра знаходить файл.')}</small></label>}
     {(documents&&mode?.kind==='upload'||mode?.kind==='edit'&&original!==null)&&<label>{documents?t('JSON document','JSON-документ'):t('Text contents','Вміст файлу')}<textarea rows={9} disabled={busy||!!replacement} value={body} onChange={e=>setBody(e.target.value)}/></label>}
     {!documents&&<label>{mode?.kind==='edit'?t('Replace with a file','Замінити файлом'):t('Choose a file','Вибрати файл')}<input type="file" disabled={busy} onChange={e=>selectFile(e.target.files?.[0]??null)}/></label>}
    </>}
    {modalError&&<p role="alert">{modalError}</p>}
    <div className="cd-file-actions">
     <button type="button" data-dialog-focus disabled={busy} className="dev-secondary" onClick={close}>{t('Cancel','Скасувати')}</button>
     <button type="button" className={mode?.kind==='delete'?'cd-delete':'cd-primary'} disabled={busy||(!mode||mode.kind==='upload'&&((!documents&&!replacement)||!keyShape.test(key))||mode.kind==='edit'&&!replacement&&(original===null||original===body))} onClick={submit}>{mode?.kind==='delete'?(documents?t('Delete document','Видалити документ'):t('Delete file','Видалити файл')):t('Save','Зберегти')}</button>
    </div>
   </>}
  </ModalFrame>
 </div>
}
