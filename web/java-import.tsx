import {useState,FormEvent} from 'react'
import {t} from './language'

const converter='/id/java/prepare.js'
export function JavaImport({number,owner,refresh}:{number:number,owner:boolean,refresh:()=>Promise<void>}){
 const [file,setFile]=useState<File>()
 const [screen,setScreen]=useState('')
 const [busy,setBusy]=useState(false)
 const [message,setMessage]=useState('')
 const jar=file?.name.toLowerCase().endsWith('.jar')
 async function upload(event:FormEvent<HTMLFormElement>){
  event.preventDefault()
  if(!file||busy)return
  const form=event.currentTarget
  setBusy(true)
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
   form.reset()
   setFile(undefined)
   setScreen('')
   setMessage(owner?t('Queued. Open the home screen on your console.','Додано до черги. Відкрийте головний екран на консолі.'):t('Request sent to the console owner.','Запит надіслано власнику консолі.'))
   await refresh()
  }catch(e){setMessage(e instanceof Error?e.message:t('Import failed','Не вдалося імпортувати гру'))}
  finally{setBusy(false)}
 }
 return <form onSubmit={upload}>
  <h2>{t('Import a Java ME game','Імпорт гри Java ME')}</h2>
  <p>{t('JAR files are converted in your browser. The private J2P package is kept until installation or for up to 24 hours.','Файли JAR перетворюються у вашому браузері. Приватний пакет J2P зберігається до встановлення або до 24 годин.')}</p>
  <label>{t('JAR or J2P game file','Файл гри JAR або J2P')}<input type="file" accept=".jar,.j2p" required disabled={busy}
   onChange={e=>{setFile(e.target.files?.[0]);setScreen('');setMessage('')}}/></label>
   {jar&&<label>{t('Game screen','Екран гри')}
    <select value={screen} disabled={busy} onChange={e=>setScreen(e.target.value)}>
     <option value="">{t('Auto','Авто')}</option>
     <option value="128x128">{t('Square','Квадратний')} (128 × 128)</option>
     <option value="320x240">{t('Widescreen','Широкий')} (320 × 240)</option>
     <option value="240x320">{t('Portrait','Вертикальний')} (240 × 320)</option>
    </select></label>}
  {file&&!jar&&<p>{t('The screen size from the package will be kept.','Розмір екрана буде взято з пакета.')}</p>}
  <button disabled={!file||busy}>{owner?t('Add game','Додати гру'):t('Request installation','Запит на встановлення')}</button>
  <p role="status">{message}</p>
 </form>
}
