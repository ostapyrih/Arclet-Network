import {Dropzone} from './dropzone'
import {Dropdown} from './dropdown'
import {useRef,useState,type FormEvent} from 'react'
import {t} from './language'
import {inspectJarMedia} from './java-import-archive'
import {encodedIcon,importGameCover,importGameIcon,JavaArtwork,JavaIconPreview,mediaAccept,type ImportedCover} from './java-import-art'
import './java-import-media.css'

const converter='/id/java/prepare.js'
export function JavaImport({number,owner,refresh}:{number:number,owner:boolean,refresh:()=>Promise<void>}){
 const [file,setFile]=useState<File>()
 const [screen,setScreen]=useState('')
 const [busy,setBusy]=useState(false)
 const [message,setMessage]=useState('')
 const [failed,setFailed]=useState(false)
 const [title,setTitle]=useState('')
 const [automatic,setAutomatic]=useState<Uint8Array>()
 const [custom,setCustom]=useState<Uint8Array>()
 const [cover,setCover]=useState<ImportedCover>()
 const [inspecting,inspect]=useState(false)
 const [preparing,setPreparing]=useState(false)
 const [artError,setArtError]=useState('')
 const selection=useRef(0)
 const gameName=title||file?.name.replace(/\.(jar|j2p)$/i,'')||t('Java ME game','Гра Java ME')
 const icon=custom??automatic
 const pending=busy||inspecting||preparing
 function pick(files:File[]){
  const [picked]=files
  const serial=++selection.current
  setFile(undefined);setScreen('');setFailed(false);setTitle('')
  setAutomatic(undefined);setCustom(undefined);setCover(undefined);inspect(false);setPreparing(false);setArtError('')
  if(files.length!==1||!picked||!(/\.(jar|j2p)$/i.test(picked.name))){
   setFailed(true);setMessage(t('Choose one JAR or J2P file.','Виберіть один файл JAR або J2P.'));return
  }
  if(!picked.size||picked.size>16*1024*1024){
   setFailed(true);setMessage(t('The file must be non-empty and up to 16 MiB.','Файл має бути непорожнім і не більшим за 16 МіБ.'));return
  }
  setFile(picked);setMessage('')
  if(!owner)return
  inspect(true)
  void (async()=>{
   try{
    if(/\.j2p$/i.test(picked.name)){
     const header=new Uint8Array(await picked.slice(0,64).arrayBuffer())
     if(serial===selection.current&&header.length===64&&String.fromCharCode(...header.slice(0,4))==='J2PK'){
      const name=new TextDecoder().decode(header.slice(32)).split('\x00',1)[0].trim()
      setTitle(name)
     }
     return
    }
    const media=await inspectJarMedia(picked)
    if(serial!==selection.current)return
    if(media.title)setTitle(media.title)
    if(media.icons)for await(const source of media.icons()){
     if(serial!==selection.current)return
     try{
      const data=await importGameIcon(source)
      if(serial===selection.current)setAutomatic(data)
      break
     }catch{}
    }
   }catch{/* An invalid preview must not block importing the game. */}
   finally{if(serial===selection.current)inspect(false)}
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
 const jar=file?.name.toLowerCase().endsWith('.jar')
 async function upload(event:FormEvent<HTMLFormElement>){
  event.preventDefault()
  if(!file||pending)return
  setBusy(true);setFailed(false)
  try{
   if(!jar&&!file.name.toLowerCase().endsWith('.j2p'))throw Error(t('Choose a JAR or J2P file.','Виберіть файл JAR або J2P.'))
   if(file.size>16*1024*1024)throw Error(t('The file is larger than 16 MiB.','Файл більший за 16 МіБ.'))
   setMessage(t('Preparing the game in your browser…','Готуємо гру в браузері…'))
   const payload:Blob=jar?await (await import(converter)).prepareJar(file,screen):file
   if(payload.size>4*1024*1024+4096)throw Error(t('The package is larger than 4 MiB.','Пакет більший за 4 МіБ.'))
   setMessage(t('Uploading the package…','Завантажуємо пакет…'))
   let body:Blob|FormData=payload
   if(owner&&(icon||cover)){
    const parts=new FormData()
    parts.append('package',payload,'game.j2p')
    if(icon)parts.append('icon',new Blob([new Uint8Array(icon)],{type:'application/octet-stream'}),'icon.rgb332')
    if(cover)parts.append('cover',cover.file,'cover.jpg')
    body=parts
   }
   const response=await fetch('/api/v1/id/import?console='+number,{
    method:'POST',headers:body instanceof FormData?undefined:{'Content-Type':'application/octet-stream'},body
   })
   if(!response.ok)throw Error(response.status===409?t('Check the package and make sure this game is not already queued.','Перевірте пакет і переконайтеся, що цієї гри ще немає в черзі.'):
    response.status===401?t('Check your session and access to the console.','Перевірте свій сеанс і доступ до консолі.'):t('Could not upload the package.','Не вдалося завантажити пакет.'))
   setFile(undefined)
   setScreen('');setTitle('');setAutomatic(undefined);setCustom(undefined);setCover(undefined);setArtError('')
   setMessage(owner?t('Queued. Open the home screen on your console.','Додано до черги. Відкрийте головний екран на консолі.'):t('Request sent to the console owner.','Запит надіслано власнику консолі.'))
   await refresh()
  }catch(e){setFailed(true);setMessage(e instanceof Error?e.message:t('Import failed','Не вдалося імпортувати гру'))}
  finally{setBusy(false)}
 }
 const hint=file
  ?`${Math.ceil(file.size/1024).toLocaleString()} KiB · ${jar?'JAR':'J2P'}`
  :t('JAR or J2P · up to 16 MiB','JAR або J2P · до 16 МіБ')
 return <form className="game-upload" onSubmit={upload}>
  <h2>{t('Import a Java ME game','Імпорт гри Java ME')}</h2>
  <p>{t('JAR files are converted in your browser. The private J2P package is kept until installation or for up to 24 hours.','Файли JAR перетворюються у вашому браузері. Приватний пакет J2P зберігається до встановлення або до 24 годин.')}</p>
  <Dropzone className={'account-drop'+(file?' has-file':'')} title={file?.name??t('Drop a game here','Перетягніть гру сюди')}
    accept=".jar,.j2p" hint={hint} busy={busy} onFiles={pick}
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
  <button disabled={!file||pending}>{owner?t('Add game','Додати гру'):t('Request installation','Запит на встановлення')}</button>
  <p className="file-upload-state" role={failed?'alert':'status'}>{message}</p>
 </form>
}
