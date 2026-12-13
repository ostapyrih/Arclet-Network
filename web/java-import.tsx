import {useState,FormEvent} from 'react'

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
   if(!jar&&!file.name.toLowerCase().endsWith('.j2p'))throw Error('Обери JAR або J2P.')
   if(file.size>16*1024*1024)throw Error('Файл перевищує 16 МіБ.')
   setMessage('Підготовка гри у браузері…')
   const payload:Blob=jar?await (await import(converter)).prepareJar(file,screen):file
   if(payload.size>4*1024*1024+4096)throw Error('Пакет перевищує 4 МіБ.')
   setMessage('Надсилання пакета…')
   const response=await fetch('/api/v1/id/import?console='+number,{
    method:'POST',headers:{'Content-Type':'application/octet-stream'},body:payload
   })
   if(!response.ok)throw Error(response.status===409?'Перевір пакет і чи немає цієї гри в черзі.':
    response.status===401?'Перевір сеанс і доступ до консолі.':'Не вдалося завантажити пакет.')
   form.reset()
   setFile(undefined)
   setScreen('')
   setMessage(owner?'Додано до черги. Відкрий головний екран консолі.':'Запит надіслано власнику.')
   await refresh()
  }catch(e){setMessage(e instanceof Error?e.message:'Помилка імпорту')}
  finally{setBusy(false)}
 }
 return <form onSubmit={upload}>
  <h2>Імпорт Java ME</h2>
  <p>JAR конвертується у браузері. Приватний пакет J2P зберігається до встановлення або до 24 годин.</p>
  <label>Гра JAR або J2P<input type="file" accept=".jar,.j2p" required disabled={busy}
   onChange={e=>{setFile(e.target.files?.[0]);setScreen('');setMessage('')}}/></label>
  {jar&&<label>Екран телефона (ширина × висота)
   <input placeholder="Авто" value={screen} disabled={busy} pattern="[0-9]{1,4}[xX][0-9]{1,4}" title="Наприклад, 128x128"
    onChange={e=>setScreen(e.target.value)}/></label>}
  {file&&!jar&&<p>Збережемо розмір екрана з пакета.</p>}
  <button disabled={!file||busy}>{owner?'Додати гру':'Запросити встановлення'}</button>
  <p role="status">{message}</p>
 </form>
}
