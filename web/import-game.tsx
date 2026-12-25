import {apiFetch} from './api'
import {Dropzone} from './dropzone'
import {Dropdown} from './dropdown'
import {useLayoutEffect,useRef,useState,type FormEvent} from 'react'
import {t} from './language'
import {inspectImportSource,javaInputLimit} from './import-game-formats'
import {encodedIcon,importGameCover,importGameIcon,JavaArtwork,JavaIconPreview,mediaAccept,type ImportedCover} from './java-import-art'
import './java-import-media.css'
import {labels,size,type Device} from './console-data'
import {InstallPlacementDialog,asksInstallTarget,resolveTarget,installPlacementError,placementChanged,spaceError,type InstallTarget} from './install-placement'

type DetectedImport=NonNullable<Awaited<ReturnType<typeof inspectImportSource>>>
export function ImportGame({device,refresh}:{device:Device,refresh:()=>Promise<void>}){
 const {number,owner}=device
 const [prepared,setPrepared]=useState<Blob>()
 const installButton=useRef<HTMLButtonElement>(null)
 const currentDevice=useRef(device)
 useLayoutEffect(()=>{currentDevice.current=device},[device])
 const [selected,setSelected]=useState<DetectedImport>()
 const file=selected?.file
 const [screen,setScreen]=useState('')
 const [busy,setBusy]=useState(false)
 const [message,setMessage]=useState('')
 const [failed,setFailed]=useState(false)
 const [automatic,setAutomatic]=useState<Uint8Array>()
 const [custom,setCustom]=useState<Uint8Array>()
 const [cover,setCover]=useState<ImportedCover>()
 const [inspecting,inspect]=useState(false)
 const [preparing,setPreparing]=useState(false)
 const [artError,setArtError]=useState('')
 const selection=useRef(0)
 const gameName=selected?.preview.title||file?.name.replace(/\.(jar|j2p)$/i,'')||t('Imported game','Імпортована гра')
 const icon=custom??automatic
 const pending=busy||inspecting||preparing
 function pick(files:File[]){
  const [picked]=files
  const serial=++selection.current
  setSelected(undefined);setScreen('');setFailed(false)
  setAutomatic(undefined);setCustom(undefined);setCover(undefined);inspect(false);setPreparing(false);setArtError('')
  if(files.length!==1||!picked){
   setFailed(true);setMessage(t('Choose one game file.','Вибери один файл гри.'));return
  }
  if(!picked.size||picked.size>javaInputLimit){
   setFailed(true);setMessage(t('The file must be non-empty and up to 16 MiB.','Файл має бути непорожнім і не більшим за 16 МіБ.'));return
  }
  setMessage(t('Checking the game format…','Перевіряємо формат гри…'))
  inspect(true)
  void (async()=>{
   try{
    const detected=await inspectImportSource(picked)
    if(serial!==selection.current)return
    if(!detected)throw Error('Unsupported game format')
    setSelected(detected);setMessage('')
    if(owner&&detected.preview.icons)for await(const source of detected.preview.icons()){
     if(serial!==selection.current)return
     try{
      const data=await importGameIcon(source)
      if(serial===selection.current)setAutomatic(data)
      break
     }catch{}
    }
   }catch{
    if(serial===selection.current){
     setFailed(true);setMessage(t('Unsupported game format. Choose a Java ME JAR or a prepared J2P package.',
      'Непідтримуваний формат гри. Вибери JAR для Java ME або готовий пакет J2P.'))
    }
   }finally{if(serial===selection.current)inspect(false)}
  })()
 }
 function chooseArt(files:File[],kind:'icon'|'cover'){
  if(files.length!==1){setArtError(t('Choose one image.','Виберіть одне зображення.'));return}
  const serial=selection.current
  setPreparing(true);setArtError('')
  void (async()=>{
   try{
    if(kind==='icon'){
     const art=await importGameIcon(files[0])
     if(serial===selection.current)setCustom(art)
    }else{
     const art=await importGameCover(files[0])
     if(serial===selection.current)setCover(art)
    }
   }catch(e){if(serial===selection.current)setArtError(e instanceof Error?e.message:String(e))}
   finally{if(serial===selection.current)setPreparing(false)}
  })()
 }
 const jar=selected?.source.kind==='jar'
 const installLabel=owner?labels.install:t('Request installation','Запит на встановлення')
 async function prepare(event:FormEvent<HTMLFormElement>){
  event.preventDefault()
  if(!selected||pending||prepared)return
  setBusy(true);setFailed(false)
  try{
   if(selected.file.size>javaInputLimit)throw Error(t('The file is larger than 16 MiB.','Файл більший за 16 МіБ.'))
   setMessage(t('Preparing the game in your browser…','Готуємо гру в браузері…'))
   const payload=await selected.source.prepare(selected.file,screen)
   if(payload.size>selected.source.packageLimit)throw Error(t('The package is larger than 4 MiB.','Пакет більший за 4 МіБ.'))
   const latest=currentDevice.current
   if(asksInstallTarget(latest)){
    setMessage('');setPrepared(payload)
   }else await upload(payload,resolveTarget(latest))
  }catch(e){setFailed(true);setMessage(e instanceof Error?e.message:t('Import failed','Не вдалося імпортувати гру'))}
  finally{setBusy(false)}
 }
 async function upload(payload:Blob,target:InstallTarget|undefined){
  if(!selected)return
  const issue=installPlacementError(currentDevice.current,target,payload.size)
  if(issue)throw Error(issue)
  setMessage(t('Uploading the package: ','Завантажуємо пакет: ')+size(payload.size)+'…')
  let body:Blob|FormData=payload
  if(owner&&(icon||cover)){
   const parts=new FormData()
   parts.append('package',payload,'game.'+selected.source.extension)
   if(icon)parts.append('icon',new Blob([new Uint8Array(icon)],{type:'application/octet-stream'}),'icon.rgb332')
   if(cover)parts.append('cover',cover.file,'cover.jpg')
   body=parts
  }
  const response=await apiFetch('/api/v1/id/import?console='+number+(target?'&storage_target='+encodeURIComponent(target):''),{
   method:'POST',headers:body instanceof FormData?undefined:{'Content-Type':'application/octet-stream'},body
  })
  if(response.status===507){
   const result=await response.json().catch(()=>({})) as {error?:string}
   const need=/^need:(\d+)/.exec(result.error??'')
   throw Error(need?spaceError(Number(need[1]),target):t('Not enough space on the console.','На консолі недостатньо місця.'))
  }
  if(!response.ok)throw Error(response.status===409?t('Check the package and make sure this game is not already queued.','Перевірте пакет і переконайтеся, що цієї гри ще немає в черзі.'):
   response.status===422&&target?t('Check the package and whether the console firmware supports the selected storage.','Перевір пакет і чи підтримує прошивка вибране сховище.'):
   response.status===401?t('Check your session and access to the console.','Перевірте свій сеанс і доступ до консолі.'):t('Could not upload the package.','Не вдалося завантажити пакет.'))
  setSelected(undefined)
  setScreen('');setAutomatic(undefined);setCustom(undefined);setCover(undefined);setArtError('')
  setMessage(owner?t('Queued. Open the home screen on your console.','Додано до черги. Відкрийте головний екран на консолі.'):t('Request sent to the console owner.','Запит надіслано власнику консолі.'))
  await refresh()
 }
 async function confirm(target:InstallTarget){
  if(!prepared||busy)return
  setPrepared(undefined)
  setBusy(true);setFailed(false)
  try{
   if(!asksInstallTarget(currentDevice.current))throw Error(placementChanged())
   await upload(prepared,target)
  }catch(e){setFailed(true);setMessage(e instanceof Error?e.message:t('Import failed','Не вдалося імпортувати гру'))}
  finally{setBusy(false)}
 }
 const hint=selected
  ?`${Math.ceil(selected.file.size/1024).toLocaleString()} KiB · ${selected.source.label}`
  :t('JAR or J2P · up to 16 MiB','JAR або J2P · до 16 МіБ')
 return <>
 <form className="game-upload" onSubmit={prepare}>
  <h2>{t('Import Game','Імпортувати гру')}</h2>
  <p>{t('Supported now: Java ME. JAR files are prepared in your browser. Private packages are kept until installation or for up to 24 hours.','Зараз підтримується Java ME. Файли JAR готуються у браузері. Приватні пакети зберігаються до встановлення або до 24 годин.')}</p>
  <Dropzone className={'account-drop'+(file?' has-file':'')} title={file?.name??t('Drop a game here','Перетягніть гру сюди')}
    accept="" hint={hint} busy={busy} onFiles={pick}
    actionLabel={file?t('Change file','Змінити файл'):t('Choose game file','Вибрати файл гри')}/>
   {jar&&<label>{t('Game screen','Екран гри')}
    <Dropdown label={t('Game screen','Екран гри')} value={screen} disabled={busy} onChange={setScreen} options={[
     {value:'',label:t('Auto','Авто')},
     {value:'128x128',label:t('Square','Квадратний')+' (128 × 128)'},
     {value:'320x240',label:t('Widescreen','Широкий')+' (320 × 240)'},
     {value:'240x320',label:t('Portrait','Вертикальний')+' (240 × 320)'}]}/></label>}
  {file&&!jar&&<p>{t('The screen size from the package will be kept.','Розмір екрана буде взято з пакета.')}</p>}
  {file&&owner&&<div className="java-import-media" aria-busy={inspecting||preparing}>
   <h3>{t('Private artwork','Приватне оформлення')}</h3>
   <div className="java-media-grid">
    <div><h4>{t('Game icon','Іконка гри')}</h4>
     <p>{inspecting?t('Checking the game manifest…','Перевіряємо маніфест гри…'):
      custom?t('Using your image.','Використовуємо ваше зображення.'):
      automatic?t('From the game manifest.','Із маніфесту гри.'):
      t('No icon in use. The game will use initials.','Іконку не вибрано. Для гри відображатимуться ініціали.')}</p>
     <JavaIconPreview title={gameName} value={icon}/>
     <Dropzone className="account-drop" title={t('Choose icon image','Вибрати зображення іконки')}
      accept={mediaAccept} busy={pending} onFiles={files=>chooseArt(files,'icon')}/>
     {custom&&<button type="button" className="b" disabled={pending} onClick={()=>{setCustom(undefined);setArtError('')}}>
      {automatic?t('Use manifest icon','Використати іконку з маніфесту'):t('Use initials','Використати ініціали')}
     </button>}
    </div>
    <div><h4>{t('Web cover','Обкладинка для сайту')}</h4>
     <p>{t('Optional. Choose a cover or a gameplay screenshot. It stays in your private console library.','Необов’язково. Виберіть обкладинку або скріншот гри. Зображення залишиться у вашій приватній бібліотеці консолі.')}</p>
     <JavaArtwork title={gameName} icon={icon&&encodedIcon(icon)} cover={cover}/>
     <Dropzone className="account-drop" title={t('Choose cover image','Вибрати зображення обкладинки')}
      accept={mediaAccept} busy={pending} onFiles={files=>chooseArt(files,'cover')}/>
     {cover&&<button type="button" className="b" disabled={pending} onClick={()=>{setCover(undefined);setArtError('')}}>
      {t('Remove cover','Прибрати обкладинку')}
     </button>}
    </div>
   </div>
   {artError&&<p role="alert">{artError}</p>}
  </div>}
  <button type="submit" ref={installButton} disabled={!file||pending}>{installLabel}</button>
  <p className="file-upload-state" role={failed?'alert':'status'}>{message}</p>
 </form>
 {prepared&&<InstallPlacementDialog device={device} opener={installButton.current} game={gameName} bytes={prepared.size} exact
  confirmLabel={installLabel} onDismiss={()=>setPrepared(undefined)} onConfirm={target=>void confirm(target)}/>}
 </>
}
