import {consoleApi as api} from './console-api'
import {storeFragmentID,storeInstallSignInPath} from './site-route'
import {capabilityFacts,systemVersionLabel} from './build-compatibility'
import {GameTitle} from './game-title'
import {hasGameUpdate} from './game-version'
import {catalogGenre,genreLabel,storeGenres} from './store-genres'
import {Dropdown} from './dropdown'
import {ModalFrame} from './modal-frame'
import {Consoles} from './consoles'
import {Cover,GameIcon} from './cover'
import {ScreenshotGallery} from './screenshot-gallery'
import {useEffect,useState,useRef} from 'react'
import {localized,t} from './language'
import {canQueueStoreGame,refreshStoreCatalog,useStoreCatalog,useStoreGame,type CatalogGame as Game} from './store-catalog'
import {type Device,labels,consoleLabel,size,hasJob} from './console-data'
import {InstallPlacementDialog,asksInstallTarget,resolveTarget,requiresTarget,targetSupportError,targetLabel,legacyTargetLabel,placementChanged,type InstallTarget} from './install-placement'
export {consoleLabel} from './console-data'
function gameCover(g:Game){
 const src=g.cover
 if(src)return <Cover key={src} src={src}/>
 if(g.icon_base64)return <div key={g.icon_base64} className="icon-art"><GameIcon icon={g.icon_base64}/></div>
 return <Cover key={src} src={src}/>
}
const consoleName=(d:Device)=>`${consoleLabel(d)} · ${d.owner?t('Owner','Власник'):t('Player','Гравець')}`
const consoleStatus=(d:Device)=>`${d.online?t('Online','Онлайн'):t('Offline','Офлайн')} · ${d.firmware?`OS ${d.firmware} · ${size(d.free)} ${t('free','вільно')}`:t('Waiting for console data','Очікуємо дані з консолі')}`
const category=(g:Game)=>genreLabel(catalogGenre(g))
const capabilityNames:Record<string,string>={
 mono:t('Monochrome graphics','Монохромна графіка'),color:t('Color graphics','Кольорова графіка'),
 audio:t('Audio','Звук'),net:t('Network access','Доступ до мережі'),sd:t('SD card','Карта SD'),
 rumble:t('Vibration','Вібрація'),local:t('Nearby multiplayer','Локальна мережева гра')
}
function capabilities(g:Game){
 const features=new Set([...(g.display||[]),...(g.requires?.features||[]),...(g.uses?.features||[])])
 const values=Array.from(features,key=>capabilityNames[key]||key)
 if(g.match)values.push(t('Online multiplayer','Онлайн-мультиплеєр'))
 if(g.requires?.axes)values.push(t('Analog controls','Аналогове керування'))
 return values.join(', ')
}
function installOperation(d:Device,g:Game){
 if(!(g.id in d.games))return 'install'
 if(hasGameUpdate(d.games[g.id],g.versionCode))return 'update'
}
function downloadSize(g:Game,modern=false){
 const mib=1024*1024
 return modern&&g.size>=mib?`${+(g.size/mib).toFixed(2)} MiB`:size(g.size)
}
function ProductDetails({game:g,modern=false}:{game:Game;modern?:boolean}){
 const screenshots=g.screenshots
 const facts=[
  [t('Author','Автор'),g.author],
  [t('Publisher','Видавець'),g.publisher],
  [t('Genre','Жанр'),category(g)],
  [t('Version','Версія'),g.version],
  [t('System version','Версія системи'),g.systemVersion?systemVersionLabel(g.systemVersion):undefined],
  [t('Download size','Розмір файлу'),downloadSize(g,modern)],
  [t('Game ID','ID гри'),g.id],
  ...(g.compatibility?capabilityFacts(g.compatibility):[[t('Capabilities','Можливості'),capabilities(g)]]),
  [t('License','Ліцензія'),g.license],
 ]
 const source=g.source_url
 return <div className="product-details">
  {screenshots.length>0&&<ScreenshotGallery key={g.id} name={localized(g.name)} images={screenshots}/>}
  <section aria-labelledby="product-info-title">
   <h2 id="product-info-title">{t('Game information','Інформація про гру')}</h2>
   <dl>{facts.filter(([,value])=>value).map(([label,value])=><div key={label}><dt>{label}</dt><dd>{value}</dd></div>)}</dl>
   {source&&<a href={source}>{t('Source code','Вихідний код')}</a>}
  </section>
 </div>
}
type CompanionProps={shop:true,nick?:string,link?:never}|{shop?:false,nick:string,link:(trigger:HTMLButtonElement)=>void}
export function Companion({nick,shop,link}:CompanionProps){
 const catalog=useStoreCatalog(!!shop)
 const games=catalog.games?Array.from(catalog.games.values()):[]
 const [devices,setDevices]=useState<Device[]>()
 const storageKey='arclet-console-'+nick
 const [selected,select]=useState(()=>shop?0:Number(sessionStorage.getItem(storageKey)))
 const [hash,setHash]=useState(location.hash)
 const [query,search]=useState('')
 const [genre,filter]=useState('')
 const [error,setError]=useState('')
 const [busy,setBusy]=useState(false)
 const [target,setTarget]=useState<Game>()
 const [storage,setStorage]=useState<{game:Game,number:number}>()
 const [feedback,setFeedback]=useState<{game:string,text:string,error?:boolean}>()
 const installOpener=useRef<HTMLButtonElement>(null)
 const serial=useRef(0)
 const d=devices?.find(x=>x.number===selected)??devices?.[0]
 const [refreshError,setRefreshError]=useState(false)
 async function refresh(){
  const n=++serial.current
  try{
   const data:{devices:Device[]}=await api('devices')
   if(serial.current===n){setDevices(data.devices);setRefreshError(false)}
   return data.devices
  }catch(e){
   if(serial.current===n)setRefreshError(true)
   throw e
  }
 }
 useEffect(()=>{
  if(!shop)return
  const onHash=()=>{setHash(location.hash);setTarget(undefined);setStorage(undefined);window.scrollTo(0,0)}
  window.addEventListener('hashchange',onHash)
  return ()=>window.removeEventListener('hashchange',onHash)
 },[shop])
 useEffect(()=>{
  if(!nick)return
  const load=()=>refresh().catch(()=>{})
  load()
  const timer=setInterval(load,10000)
  return ()=>clearInterval(timer)
 },[nick,shop])
 async function send(op:string,body:object){
  if(!d||busy)return false
  setBusy(true);setError('')
  try{await api(op,{console:d.number,...body});await refresh().catch(()=>{});return true}
  catch(e){setError(e instanceof Error?e.message:t('Connection unavailable','Немає з’єднання'));return false}
  finally{setBusy(false)}
 }
 const detailID=storeFragmentID(hash)
 const summary=detailID?catalog.games?.get(detailID):undefined
 const featured=games.find(g=>g.genre==='rpg')??games[0]
 const readOnlyCatalog=catalog.protocol===2
 const placementEnabled=catalog.status==='ready'&&catalog.protocol===1
 useEffect(()=>{
  if(!placementEnabled){setTarget(undefined);setStorage(undefined)}
 },[placementEnabled])
 const complete=useStoreGame(catalog.revision,shop?(summary??(!query&&!genre?featured:undefined)):undefined,catalog.protocol)
 if(!shop)return <Consoles nick={nick} devices={devices} selected={d} busy={busy} link={link}
  onUnlinked={number=>{
   ++serial.current
   setDevices(list=>list?.filter(x=>x.number!==number))
   select(0);sessionStorage.removeItem(storageKey)
   refresh().catch(()=>{})
   requestAnimationFrame(()=>document.querySelector<HTMLButtonElement>('.consoles .head button')?.focus())
  }} error={error} refreshError={refreshError} refresh={async()=>{await refresh().catch(()=>{})}}
  select={number=>{select(number);setError('');sessionStorage.setItem(storageKey,String(number))}} send={send}/>

 const visible=games.filter(g=>(!genre||catalogGenre(g)===genre)&&
   [g.name.uk,g.name.en,g.author,g.publisher,g.id].join(' ').toLowerCase().includes(query.trim().toLowerCase()))
 const storageDevice=storage&&devices?.find(device=>device.number===storage.number)
 const nameChanged=t('The console or game status changed. Press Install again.','Стан гри або консолі змінився. Натисни «Встановити» ще раз.')
 async function queueInstall(g:Game,destination:Device,operation:'install'|'update',placement?:InstallTarget){
  if(!canQueueStoreGame(g))return
  setTarget(undefined);setStorage(undefined)
  setFeedback(undefined)
  setBusy(true)
  try{
   await api('enqueue',{console:destination.number,game:g.id,operation,...(placement?{storage_target:placement}:{})})
   setFeedback({game:g.id,text:destination.owner?t(`Added to the queue for ${consoleLabel(destination)}.`,`Додано до черги консолі «${consoleLabel(destination)}».`):t(`Request sent to the owner of ${consoleLabel(destination)}.`,`Запит надіслано власнику консолі «${consoleLabel(destination)}».`)})
   if(placement)setFeedback(previous=>previous&&({...previous,text:previous.text+' '+t('Storage: ','Сховище: ')+targetLabel(placement)+'.'}))
  }catch(e){
   setFeedback({game:g.id,error:true,text:e instanceof Error?e.message:t('Connection unavailable','Немає з’єднання')})
  }finally{
   await refresh().catch(()=>{})
   setBusy(false)
  }
 }
 function chooseConsole(g:Game,device:Device){
  const operation=installOperation(device,g)
  if(busy||!operation||hasJob(device,g.id)||!canQueueStoreGame(g))return
  if(operation==='update')return void queueInstall(g,device,operation)
  if(asksInstallTarget(device)){
   setTarget(undefined)
   setStorage({game:g,number:device.number})
   return
  }
  const placement=resolveTarget(device)
  const issue=targetSupportError(device,placement)
  if(issue){
   setTarget(undefined)
   setFeedback({game:g.id,error:true,text:issue})
   return
  }
  void queueInstall(g,device,operation,placement)
 }
 function confirmStorage(placement:InstallTarget){
  if(!storage||busy||!canQueueStoreGame(storage.game))return
  const {game}=storage
  if(!storageDevice||installOperation(storageDevice,game)!=='install'||hasJob(storageDevice,game.id)){
   setStorage(undefined)
   setFeedback({game:game.id,error:true,text:nameChanged})
   return
  }
  const issue=!asksInstallTarget(storageDevice)?placementChanged():targetSupportError(storageDevice,placement)
  if(issue){
   setStorage(undefined)
   setFeedback({game:game.id,error:true,text:issue})
   return
  }
  void queueInstall(game,storageDevice,'install',placement)
 }
 async function startInstall(g:Game,trigger:HTMLButtonElement){
  if(busy||!canQueueStoreGame(g))return
  installOpener.current=trigger
  setFeedback(undefined)
  setBusy(true)
  let available:Device[]
  try{available=await refresh()}
  catch{setFeedback({game:g.id,error:true,text:t('Could not refresh the console list. Try again.','Не вдалося оновити список консолей. Спробуйте знову.')});return}
  finally{setBusy(false)}
  if(!canQueueStoreGame(g))return
  if(available.length>1)setTarget(g)
  else if(available.length===1)chooseConsole(g,available[0])
 }
 function install(g:Game){
  if(readOnlyCatalog)return <small>{t('Catalog preview only. Installation is not available here.','Це попередній перегляд каталогу. Встановлення тут недоступне.')}</small>
  if(!nick)return <a className="cta" href={storeInstallSignInPath(g.id)}>{t('Sign in to install','Увійти, щоб встановити')}</a>
  if(devices?.length===0)return <a className="cta" href="/id/">{t('Link a console','Прив’язати консоль')}</a>
  const choices=devices?.filter(device=>installOperation(device,g))
  const available=choices?.filter(device=>!hasJob(device,g.id))
  const operation=!available||available.some(device=>installOperation(device,g)==='install')?'install':'update'
  return <>
   {choices?.length===0?<a href="/id/">{t('Installed','Встановлено')} ✓</a>:
    <button disabled={busy||!placementEnabled||available?.length===0} onClick={e=>void startInstall(g,e.currentTarget)}>
     {available?.length===0?labels.queued:(devices?.length===1&&!devices[0].owner?t('Request · ','Запит · '):'')+labels[operation]}
    </button>}
   {devices?.length===1&&installOperation(devices[0],g)==='install'&&!requiresTarget(devices[0])&&
    <small>{legacyTargetLabel()}</small>}
   {feedback?.game===g.id&&<p role={feedback.error?'alert':'status'}>{feedback.text}</p>}
  </>
 }
 function banner(g:Game,full=false){
  const cover=full?g.cover:undefined
  const showIcon=full&&!!g.icon_base64
  const noCover=showIcon&&!cover
  return <div className={'banner'+(full?' product-banner':'')+(noCover?' product-banner-no-cover':'')}>
    {full?(noCover?null:<Cover key={cover} src={cover}/>):gameCover(g)}
   <div className="intro">
    <GameTitle className={full?'product-title':undefined} icon={showIcon?g.icon_base64:undefined}
      heading="h1" title={localized(g.name)} eyebrow={<strong>{full?category(g):t("Editor's pick",'Вибір редакції')}</strong>}/>
    <p>{localized(g.description)}</p>
    {full?install(g):
      <a className="cta" href={'#'+encodeURIComponent(g.id)}>{t('About the game','Про гру')} →</a>}
   </div>
  </div>
 }
 return <div className="shop">
   {placementEnabled&&target&&<ModalFrame open opener={installOpener.current} className="install-dialog" labelledBy="install-title" onDismiss={()=>setTarget(undefined)}>
    {close=><>
     <h2 id="install-title">{t('Choose a console','Виберіть консоль')}</h2>
     <p>{localized(target.name)}</p>
     <ul>{devices?.map(device=>{
      const operation=installOperation(device,target)
      const active=hasJob(device,target.id)
      return <li key={device.number}>
       <div><strong>{consoleName(device)}</strong><small>{consoleStatus(device)}</small>
        {operation==='update'&&<p>{t('Updates use the existing storage.','Оновлення лишається в поточному сховищі.')}</p>}</div>
        <button disabled={busy||active||!operation} aria-label={`${active?labels.queued:operation?labels[operation]:t('Installed','Встановлено')} · ${consoleLabel(device)}`} onClick={()=>chooseConsole(target,device)}>
         {active?labels.queued:operation?(device.owner?'':t('Request · ','Запит · '))+labels[operation]:`${t('Installed','Встановлено')} ✓`}
       </button>
      </li>
     })}</ul>
     <button type="button" className="link" data-dialog-focus onClick={close}>{t('Cancel','Скасувати')}</button>
    </>}
   </ModalFrame>}
   {placementEnabled&&storage&&storageDevice&&<InstallPlacementDialog device={storageDevice} opener={installOpener.current} game={localized(storage.game.name)}
    bytes={storage.game.size} confirmLabel={storageDevice.owner?labels.install:t('Request installation','Запит на встановлення')}
    onDismiss={()=>setStorage(undefined)} onConfirm={confirmStorage}/>}
  {!catalog.games&&catalog.status==='loading'?<p>{t('Loading the catalog…','Завантажуємо каталог…')}</p>:!catalog.games&&catalog.status==='error'?<p role="alert">{t('The catalog is unavailable.','Каталог недоступний.')} <button type="button" className="link" onClick={()=>void refreshStoreCatalog()}>{t('Try again','Спробувати знову')}</button></p>:
   summary?<><a className="back" href="#">← {t('All games','Усі ігри')}</a>
    {complete.game?<>{banner(complete.game,true)}<ProductDetails game={complete.game} modern={readOnlyCatalog}/></>:
     complete.failed?<p role="alert">{t('Could not load this listing.','Не вдалося завантажити сторінку гри.')} <button type="button" className="link" onClick={()=>{void refreshStoreCatalog();complete.retry()}}>{t('Try again','Спробувати знову')}</button></p>:
     <p role="status">{t('Loading the game…','Завантажуємо сторінку гри…')}</p>}</>:
   <>
    {featured&&!query&&!genre&&banner(complete.game??featured)}
    <div className="filters">
     <h2>{t('All games','Усі ігри')}</h2>
     <input type="search" aria-label={t('Search games','Пошук ігор')} placeholder={t('Title, author or publisher','Назва, автор або видавець')} value={query} onChange={e=>search(e.target.value)}/>
     <Dropdown className="store-category" label={t('Category','Категорія')} value={genre} onChange={filter}
      options={[{value:'',label:t('All categories','Усі категорії')},
       ...storeGenres.filter(g=>games.some(game=>catalogGenre(game)===g.value))]}/>
    </div>
    {!visible.length&&<p>{t('No games found.','Ігор не знайдено.')}</p>}
    <div className="shelf">{visible.map(g=>
     <article key={g.id}>
      <a className="tile" href={'#'+encodeURIComponent(g.id)}>
        {gameCover(g)}
       <h3>{localized(g.name)}</h3>
      </a>
      <p>{category(g)} · {downloadSize(g,readOnlyCatalog)}</p>
      {install(g)}
     </article>)}</div>
   </>}
 </div>
}
