import {useRef,useState} from 'react'
import type {ReactNode} from 'react'
import {t} from './language'

type Props={
  title:string
  hint?:string
  busy:boolean
  build?:boolean
  multiple?:boolean
  icon?:ReactNode
  onFiles:(files:File[])=>void
}

export function Dropzone({title,hint,busy,build,multiple,icon,onFiles}:Props){
  const picker=useRef<HTMLInputElement>(null)
  const [over,setOver]=useState(false)
  function receive(files:FileList|null){
    if(!busy&&files?.length)onFiles(Array.from(files))
  }
  return <>
    <input hidden ref={picker} type="file" accept={build?'.arc':'image/png,image/jpeg'}
      multiple={multiple} disabled={busy} onChange={event=>{
        receive(event.currentTarget.files)
        event.currentTarget.value=''
      }}/>
    <button type="button" className={'file-drop'+(over?' over':'')+(hint?'':' compact')}
      aria-label={icon?title:undefined} title={icon?title:undefined}
      disabled={busy} onClick={()=>picker.current?.click()}
       onDragOver={event=>{if(event.dataTransfer.types.includes('Files')){event.preventDefault();event.stopPropagation();if(!busy)setOver(true)}}}
      onDragLeave={()=>setOver(false)}
       onDrop={event=>{if(event.dataTransfer.files.length){event.preventDefault();event.stopPropagation();setOver(false);receive(event.dataTransfer.files)}}}>
      {hint&&<svg aria-hidden="true" width="26" height="26" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
        <path d="M12 15V3m-5 5 5-5 5 5M4 14v4q0 3 3 3h10q3 0 3-3v-4"/>
      </svg>}
      {icon||<span>{title}</span>}
      {hint&&<><small>{hint}</small><strong>{multiple?t('Choose files','Вибрати файли'):t('Choose file','Вибрати файл')}</strong></>}
    </button>
  </>
}

export function ListingFields({uk,title,description}:{uk?:boolean;title:string;description:string}){
  const [name,setName]=useState(title)
  const [body,setBody]=useState(description)
  const count=(value:string,max:number)=>{
    const n=new TextEncoder().encode(value.trim()).length
    return <small className={n>max?'excess':''}>{n} / {max} {t('bytes','Б')}</small>
  }
  return <section className="listing-fields">
    <h4>{uk?'Українська':'English'} <small>{uk?t('Optional','Необов’язково'):t('Default','Основна')}</small></h4>
    <label>{t('Game title','Назва гри')}{count(name,uk?47:31)}
      <input name={uk?'title':'title_en'} lang={uk?'uk':'en'} value={name} onChange={e=>setName(e.target.value)}
        placeholder={uk?'Назва гри':'Game title'} required={!uk} maxLength={96}/>
    </label>
    <label>{t('Description','Опис')}{count(body,4000)}
      <textarea name={uk?'description':'description_en'} lang={uk?'uk':'en'} value={body} onChange={e=>setBody(e.target.value)}
        placeholder={uk?'Про що гра і як у неї грати?':'What is the game about? How do you play?'} maxLength={4000}/>
    </label>
  </section>
}
