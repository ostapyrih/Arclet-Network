import {Dropzone} from './dropzone'
import {Dropdown} from './dropdown'
import {useState,FormEvent} from 'react'
import {t} from './language'

const converter='/id/java/prepare.js'
export function JavaImport({number,owner,refresh}:{number:number,owner:boolean,refresh:()=>Promise<void>}){
 const [file,setFile]=useState<File>()
 const [screen,setScreen]=useState('')
 const [busy,setBusy]=useState(false)
 const [message,setMessage]=useState('')
 const [failed,setFailed]=useState(false)
 function pick(files:File[]){
  const [picked]=files
  setFile(undefined);setScreen('');setFailed(false)
  if(files.length!==1||!picked||!(/\.(jar|j2p)$/i.test(picked.name))){
   setFailed(true);setMessage(t('Choose one JAR or J2P file.','Виберіть один файл JAR або J2P.'));return
  }
  if(!picked.size||picked.size>16*1024*1024){
   setFailed(true);setMessage(t('The file must be non-empty and up to 16 MiB.','Файл має бути непорожнім і не більшим за 16 МіБ.'));return
  }
  setFile(picked);setMessage('')
 }
 const jar=file?.name.toLowerCase().endsWith('.jar')
 async function upload(event:FormEvent<HTMLFormElement>){
  event.preventDefault()
  if(!file||busy)return
  setBusy(true);setFailed(false)
  try{
   if(!jar&&!file.name.toLowerCase().endsWith('.j2p'))throw Error(t('Choose a JAR or J2P file.','Виберіть файл JAR або J2P.'))
   if(file.size>16*1024*1024)throw Error(t('The file is larger than 16 MiB.','Файл більший за 16 МіБ.'))
   setMessage(t('Preparing the game in your browser…','Готуємо гру в браузері…'))
   const payload:Blob=jar?await (await import(converter)).prepareJar(file,screen):file
   if(payload.size>4*1024*1024+4096)throw Error(t('The package is larger than 4 MiB.','Пакет більший за 4 МіБ.'))
   setMessage(t('Uploading the package…','Завантажуємо пакет…'))
   const response=await fetch('/api/v1/id/import?console='+number,{
    method:'POST',headers:{'Content-Type':'application/octet-stream'},body:payload
   })
   if(!response.ok)throw Error(response.status===409?t('Check the package and make sure this game is not already queued.','Перевірте пакет і переконайтеся, що цієї гри ще немає в черзі.'):
    response.status===401?t('Check your session and access to the console.','Перевірте свій сеанс і доступ до консолі.'):t('Could not upload the package.','Не вдалося завантажити пакет.'))
   setFile(undefined)
   setScreen('')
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
  <button disabled={!file||busy}>{owner?t('Add game','Додати гру'):t('Request installation','Запит на встановлення')}</button>
  <p className="file-upload-state" role={failed?'alert':'status'}>{message}</p>
 </form>
}
