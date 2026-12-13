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
   if(!jar&&!file.name.toLowerCase().endsWith('.j2p'))throw Error('Choose a JAR or J2P file.')
   if(file.size>16*1024*1024)throw Error('The file is larger than 16 MiB.')
   setMessage('Preparing the game in your browser…')
   const payload:Blob=jar?await (await import(converter)).prepareJar(file,screen):file
   if(payload.size>4*1024*1024+4096)throw Error('The package is larger than 4 MiB.')
   setMessage('Uploading the package…')
   const response=await fetch('/api/v1/id/import?console='+number,{
    method:'POST',headers:{'Content-Type':'application/octet-stream'},body:payload
   })
   if(!response.ok)throw Error(response.status===409?'Check the package and make sure this game is not already queued.':
    response.status===401?'Check your session and access to the console.':'Could not upload the package.')
   form.reset()
   setFile(undefined)
   setScreen('')
   setMessage(owner?'Queued. Open the home screen on your console.':'Request sent to the console owner.')
   await refresh()
  }catch(e){setMessage(e instanceof Error?e.message:'Import failed')}
  finally{setBusy(false)}
 }
 return <form onSubmit={upload}>
  <h2>Import a Java ME game</h2>
  <p>JAR files are converted in your browser. The private J2P package is kept until installation or for up to 24 hours.</p>
  <label>JAR or J2P game file<input type="file" accept=".jar,.j2p" required disabled={busy}
   onChange={e=>{setFile(e.target.files?.[0]);setScreen('');setMessage('')}}/></label>
  {jar&&<label>Phone screen (width × height)
   <input placeholder="Auto" value={screen} disabled={busy} pattern="[0-9]{1,4}[xX][0-9]{1,4}" title="For example, 128x128"
    onChange={e=>setScreen(e.target.value)}/></label>}
  {file&&!jar&&<p>The screen size from the package will be kept.</p>}
  <button disabled={!file||busy}>{owner?'Add game':'Request installation'}</button>
  <p role="status">{message}</p>
 </form>
}
