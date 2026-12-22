import {InternalFreeSpace,SDCardSpace} from './console-storage'
import {ByteLimit,utf8Bytes} from './utf8-limit'
import {formatGameVersion as version} from './game-version'
import {AsyncState} from './async-state'
import {useId,useState} from 'react'
import {UnlinkConsoleDialog} from './unlink-console-dialog'
import {PencilIcon,UnlinkIcon} from './action-icons'
import {ActionButton,Actions} from './actions'
import {activeJob,consoleLabel,hasJob,labels,size,type Device,type Job} from './console-data'
import {Dropdown} from './dropdown'
import {ImportGame} from './import-game'
import {GameStorageSetting,spaceError,targetLabel} from './install-placement'
import {iconPaths} from './store-media'
import {t} from './language'
import {GameIcon} from './cover'
import {useStoreCatalog} from './store-catalog'

type Controls={
 nick:string
 busy:boolean
 send:(op:string,body:object)=>Promise<boolean>
 refresh:()=>Promise<void>
}
type Props=Controls & {
 onUnlinked:(number:number)=>void
 devices?:Device[]
 selected?:Device
 link:(trigger:HTMLButtonElement)=>void
 select:(number:number)=>void
 error:string
 refreshError:boolean
}
const role=(d:Device)=>d.owner?t('Owner','Власник'):t('Player','Гравець')
const emulatorLabel=()=>t('Emulator','Емулятор')
function EmulatorBadge(){return <span className="emulator-badge">{emulatorLabel()}</span>}
const status=(d:Device)=>d.online?t('Online','Онлайн'):t('Offline','Офлайн')
const operation:Record<string,string>={...labels,install:t('Install','Встановлення'),update:t('Update','Оновлення'),remove:t('Uninstall','Видалення')}
function Handheld(){
 return <span aria-hidden="true" className="glyph"><svg fill="none" stroke="currentColor" strokeWidth="1.6" viewBox="0 0 24 24">
  <rect x="2" y="5" width="20" height="14" rx="3"/><path d="M5 12h4m-2-2v4m10-4h1v1h-1zm2 3h1v1h-1zM10 9h5v6h-5z"/>
 </svg></span>
}
function ConsoleSerial({serial}:{serial:string}){
 const [copy,setCopy]=useState<'idle'|'done'|'error'>('idle')
 const label=t('Copy serial number','Скопіювати серійний номер')
 return <div className="console-serial">
  <span>{t('Serial number','Серійний номер')}</span>
  <button type="button" className="serial-copy" aria-label={label} title={label} onClick={async()=>{
   try{await navigator.clipboard.writeText(serial);setCopy('done')}
   catch{setCopy('error')}
  }}>
   <span className="serial-pill">
    <code>{serial}</code>
    <svg viewBox="0 0 16 16" aria-hidden="true" fill="none" stroke="currentColor" strokeWidth="1.25"
     className={copy==='done'?'serial-check':undefined}>
     {copy==='done'?<path d="m3 8 3 3 7-7"/>:
      <><rect x="5" y="5" width="8" height="8" rx="1"/><path d="M3 10V4a1 1 0 0 1 1-1h6"/></>}
    </svg>
   </span>
  </button>
  <span className={'serial-status'+(copy==='error'?' serial-error':'')} role="status">{copy==='done'?t('Copied','Скопійовано'):copy==='error'?
    t('Could not copy. Select the serial number to copy it.','Не вдалося скопіювати. Виділіть серійний номер і скопіюйте його.'):''}</span>
 </div>
}
function ConsoleCard({device:d,nick,send,busy,onUnlinked}:{device:Device}&Pick<Props,'send'|'busy'|'nick'|'onUnlinked'>){
 const [unlink,setUnlink]=useState<HTMLElement|null>(null)
 const [draft,setDraft]=useState<string>()
 const name=draft?.trim()||''
 const limitId=useId()
 const bytes=utf8Bytes(name)
 const valid=name.length>0&&bytes<=48&&name!==consoleLabel(d)
 const serial=d.owner&&typeof d.serial==='string'&&/^ARC-[A-Z0-9]{4}(?:-[A-Z0-9]{4}){2}$/.test(d.serial)?d.serial:undefined
 return <section className="card hero">
  <div className="cardHead">
   <div className="heroMain"><Handheld/><div>
    <div className="titleline"><h2>{consoleLabel(d)}</h2>{d.emulator&&<EmulatorBadge/>}<span className={d.online?'online':'offline'}>{status(d)}</span></div>
    <p className="sub">{t('Console #','Консоль №')}{d.number} · {role(d)}</p>
    {serial&&<ConsoleSerial key={serial} serial={serial}/>}
   </div></div>
   {d.owner&&draft===undefined&&<Actions label={t('Console actions','Дії консолі')}>
    <ActionButton icon={<PencilIcon/>} disabled={busy} onSelect={()=>setDraft(consoleLabel(d))}>{t('Rename','Перейменувати')}</ActionButton>
    <ActionButton icon={<UnlinkIcon/>} danger disabled={busy} onSelect={setUnlink}>{t('Unlink console','Відв’язати консоль')}</ActionButton>
   </Actions>}
  </div>
  {unlink&&<UnlinkConsoleDialog device={d} nick={nick} opener={unlink} dismiss={()=>setUnlink(null)} onUnlinked={onUnlinked}/>}
  {d.owner&&draft!==undefined&&<form className="rename" onSubmit={async e=>{
   e.preventDefault()
   if(!busy&&valid&&await send('console-name',{action:'rename',text:name}))setDraft(undefined)
  }}>
   <label>{t('Console name','Назва консолі')}<input aria-invalid={bytes>48||undefined} aria-describedby={bytes>48?limitId:undefined} autoFocus maxLength={48} value={draft} required disabled={busy} onChange={e=>setDraft(e.target.value)}/></label>
   {bytes>48&&<ByteLimit id={limitId} bytes={bytes} limit={48} error={t('Use at most 48 UTF-8 bytes.','Максимум 48 байтів UTF-8.')}/>}
   <button className="b lime" disabled={busy||!valid}>{t('Save name','Зберегти назву')}</button>
   <button className="b" type="button" disabled={busy} onClick={()=>setDraft(undefined)}>{t('Cancel','Скасувати')}</button>
  </form>}
  {d.developer&&<div className="console-developer">
   <p className="sub"><b>{t('Developer mode','Режим розробника')}</b> · {d.developer==='allowed'?
    t('Your games on this console can use Development services.','Твої ігри на цій консолі можуть користуватися сервісами Development.'):
    t('Development services do not answer this console.','Сервіси Development не відповідають цій консолі.')}</p>
   <button className="b" disabled={busy} onClick={()=>void send('console-developer',{action:d.developer==='allowed'?'revoke':'allow'})}>
    {d.developer==='allowed'?t('Revoke access','Відкликати доступ'):t('Allow access','Дозволити доступ')}</button>
  </div>}
  <div className="stats">
   <div><small>{t('Firmware','Прошивка')}</small><strong>{d.firmware||'—'}</strong></div>
   <InternalFreeSpace device={d}/>
   <div><small>{t('Installed games','Встановлено ігор')}</small><strong>{Object.keys(d.games).length}</strong></div>
   <SDCardSpace device={d}/>
  </div>
  {!d.firmware?<p className="sub">{t('Waiting for console data','Очікуємо дані з консолі')}</p>:!d.online&&
    <p className="sub">{t('Last synced data. The queue will resume when the console reconnects.','Дані з останньої синхронізації. Черга продовжиться після підключення консолі.')}</p>}
 </section>
}

function detail(j:Job){
 if(j.detail?.startsWith('need:')){
  const amount=Number(j.detail.slice(5))
  return amount>0&&Number.isSafeInteger(amount)?spaceError(amount,j.storage_target):j.detail
 }
 const placement:Record<string,string>={
  'SD unavailable':t('SD is unavailable. Insert a readable card and retry.','SD недоступна. Встав придатну карту й повтори.'),
  'internal unavailable':t('Internal storage is unavailable.','Внутрішнє сховище недоступне.'),
  'capacity unknown':t('The console could not check free space.','Консоль не змогла перевірити вільне місце.'),
  'installed on other storage':t('Already installed on another volume. The existing copy was kept.','Уже встановлено в іншому сховищі. Наявна копія лишилася.'),
  'package size unsupported':t('This console does not support a package of this size.','Ця консоль не підтримує пакет такого розміру.'),
  'invalid destination':t('This console cannot use the selected storage.','Ця консоль не може використати вибране сховище.'),
 }
 if(placement[j.detail])return placement[j.detail]
 if(j.detail==='expired')return t('The file expired after 24 hours. Upload it again.','Файл прострочено через 24 години. Завантажте його знову.')
 if(j.detail==='download')return t('Downloading','Завантаження')
 return j.detail
}

function Queue({device:d,nick,busy,send}:{device:Device}&Omit<Controls,'refresh'>){
 const priority=(j:Job)=>d.owner&&j.state==='pending'?0:j.state==='running'?1:2
 const failedPlacement=d.queue.filter(j=>j.state==='failed'&&j.storage_target).slice(0,3)
 const jobs=[...d.queue.filter(activeJob),...failedPlacement].sort((a,b)=>priority(a)-priority(b)||a.id-b.id)
 return <section className="card queue">
  <h2>{t('Queue','Черга')} <span className="count">{jobs.length}</span></h2>
  {!jobs.length&&<p className="quiet">{t('No active jobs.','Немає активних завдань.')}</p>}
  {jobs.map(j=>{
   const approval=d.owner&&j.state==='pending'
   const cancel=(j.state==='pending'||j.state==='queued')&&(j.nick===nick||(d.owner&&j.state==='queued'))
   return <div key={j.id} className={'queueRow '+j.state}>
    <div className="rowMain"><span aria-hidden="true" className="qicon">{approval?'!':j.operation==='remove'?'−':'↓'}</span>
     <div><b>{operation[j.operation]||j.operation} · {j.title||d.titles?.[j.game]||j.game}</b>
      <p className="qdesc">{[j.state!=='running'&&(labels[j.state]||(j.state==='failed'?t('Failed','Не вдалося'):'')),j.storage_target&&targetLabel(j.storage_target),j.package_bytes&&size(j.package_bytes),detail(j),'@'+j.nick].filter(Boolean).join(' · ')}</p>
     </div>
    </div>
    {j.state==='running'&&<small>{labels.running}</small>}
    {(approval||cancel)&&<div className="actions">
     {approval&&<>
      <button className="b lime" disabled={busy} onClick={()=>send('accept',{job:j.id})}>{t('Approve','Підтвердити')}</button>
      <button className="b" disabled={busy} onClick={()=>send('reject',{job:j.id})}>{t('Decline','Відхилити')}</button>
     </>}
     {cancel&&<button className="b" disabled={busy} onClick={()=>send('cancel',{job:j.id})}>{t('Cancel','Скасувати')}</button>}
    </div>}
   </div>
  })}
 </section>
}

const importedJavaID=/^java-[a-f0-9]{8}(?:[a-f0-9]{8})?$/

function Library({device:d,busy,send}:{device:Device}&Pick<Controls,'busy'|'send'>){
 const [query,search]=useState('')
 const ids=Object.keys(d.games)
 const catalog=useStoreCatalog(ids.some(id=>!importedJavaID.test(id)))
 const title=(id:string)=>d.titles?.[id]||id
 const matches=ids.filter(id=>(title(id)+' '+id).toLowerCase().includes(query.trim().toLowerCase()))
 const placeholder=t('Find a game','Знайти гру')
 return <section className="card library">
  <div className="libraryTop">
   <h2>{t('Library','Бібліотека')} <span className="count">{ids.length}</span></h2>
   {!!ids.length&&<input type="search" className="search" aria-label={placeholder} placeholder={placeholder} value={query} onChange={e=>search(e.target.value)}/>}
  </div>
  {!matches.length&&<p className="quiet">{ids.length?t('No games found.','Ігор не знайдено.'):t('No games installed.','Немає встановлених ігор.')}</p>}
  {matches.map(id=>{
   const name=title(id)
   const active=hasJob(d,id)
   const imported=importedJavaID.test(id)
   const java=d.owner&&imported
   const privateIcon=java?d.java_media?.[id]?.icon:undefined
   const icon=imported?(iconPaths(privateIcon)?privateIcon:undefined):catalog.games?.get(id)?.icon_base64
   const initials=name.match(/[A-ZА-ЯІЇЄҐ]/g)?.slice(0,2).join('')
   return <div className={'game'+(java?' private-java-game':'')} key={id}>
    <div className="rowMain">
     <span className="gameIcon" aria-hidden="true">{icon?<GameIcon icon={icon}/>:initials?.length===2?initials:Array.from(name).slice(0,2).join('').toUpperCase()}</span>
     <div><b>{name}</b><p className="gdesc">{t('Version','Версія')} {version(d.games[id])}</p></div>
    </div>
    <Actions label={t('Actions for ','Дії ')+name}>
     <button disabled={busy||active} onClick={()=>{
      if(confirm(t('Uninstall '+name+' from '+consoleLabel(d)+'? Save data will be kept.','Видалити '+name+' з консолі «'+consoleLabel(d)+'»? Збереження залишаться.')))
       send('enqueue',{game:id,operation:'remove'})
     }}>{active?labels.queued:d.owner?labels.remove:t('Request uninstall','Запит на видалення')}</button>
    </Actions>
   </div>
  })}
 </section>
}

export function Consoles({devices,selected:d,link,select,error,refreshError,nick,busy,send,refresh,onUnlinked}:Props){
 return <div className="consoles">
  <header className="head">
   <div><div className="tag">{t('Devices','Пристрої')}</div><h1>{t('My consoles','Мої консолі')}</h1>
    <p className="sub">{t('Device status, installed games and requests in one place.','Стан пристроїв, встановлені ігри та запити в одному місці.')}</p>
   </div>
   <button className="b lime big" onClick={e=>link(e.currentTarget)}><span aria-hidden="true">＋ </span>{t('Link a console','Прив’язати консоль')}</button>
  </header>
  {error&&<AsyncState kind="error">{error}</AsyncState>}
  {refreshError&&<AsyncState kind="error" retry={{label:t('Try again','Спробувати знову'),onClick:refresh,className:'b'}}>
   {t('Could not refresh the console list.','Не вдалося оновити список консолей.')}
  </AsyncState>}
  {!devices?!refreshError&&<AsyncState kind="loading">{t('Loading consoles…','Завантажуємо консолі…')}</AsyncState>:
   !d?<AsyncState kind="empty" as="section" className="card">{t('Link a console to manage its games.','Прив’яжіть консоль, щоб керувати іграми.')}</AsyncState>:<>
   <Dropdown className="mobilePicker" disabled={busy} label={t('Console','Консоль')} value={String(d.number)}
    options={devices.map(x=>({value:String(x.number),label:consoleLabel(x)+(x.emulator?' · '+emulatorLabel():'')+' · #'+x.number}))} onChange={v=>select(Number(v))}/>
   <div className="grid">
    <aside className="left">
     <p className="listTitle"><span>{t('Linked consoles','Прив’язані консолі')}</span><span>{String(devices.length).padStart(2,'0')}</span></p>
     {devices.map(x=><button key={x.number} className={'device'+(x===d?' selected':'')} aria-pressed={x===d} disabled={busy} onClick={()=>select(x.number)}>
      <Handheld/><span><strong>{consoleLabel(x)}</strong><small>{status(x)} · {role(x)} · #{x.number}</small>{x.emulator&&<EmulatorBadge/>}</span>
      {x===d&&<span className="arrow" aria-hidden="true">›</span>}
     </button>)}
    </aside>
    <div className="right" key={d.number+':'+d.owner}>
     <ConsoleCard device={d} nick={nick} busy={busy} send={send} onUnlinked={onUnlinked}/>
     <Queue device={d} nick={nick} busy={busy} send={send}/>
     <Library device={d} busy={busy} send={send}/>
     <details className="card console-preferences">
      <summary className="console-settings-heading">
       <span><b>{t('Console settings','Налаштування консолі')}</b><span className="gdesc">{t('Preferences shared with this console','Налаштування, спільні з цією консоллю')}</span></span>
       <span className="settings-chevron" aria-hidden="true">›</span>
      </summary>
      <GameStorageSetting device={d} busy={busy} save={(policy,revision)=>void send('storage-preference',{action:'set',storage_target:policy,storage_revision:revision})}/>
     </details>
     <details className="card console-import">
      <summary className="tools">
       <span><b>{t('Console tools','Інструменти консолі')}</b><span className="gdesc">{t('Add a game from a JAR or J2P file','Додати гру з файла JAR або J2P')}</span></span>
       <span className="b">{labels.import}</span>
      </summary>
      <ImportGame device={d} refresh={refresh}/>
     </details>
    </div>
   </div>
  </>}
 </div>
}
