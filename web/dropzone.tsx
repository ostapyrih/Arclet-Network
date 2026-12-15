import {useRef,useState} from 'react'
import type {ReactNode} from 'react'
import {t} from './language'

type Props={
  title:string
  hint?:string
  busy:boolean
  build?:boolean
  accept?:string
  actionLabel?:string
  className?:string
  multiple?:boolean
  icon?:ReactNode
  onFiles:(files:File[])=>void
}

export function Dropzone({title,hint,busy,build,accept,actionLabel,className,multiple,icon,onFiles}:Props){
  const picker=useRef<HTMLInputElement>(null)
  const [over,setOver]=useState(false)
  function receive(files:FileList|null){
    if(!busy&&files?.length)onFiles(Array.from(files))
  }
  return <>
    <input hidden ref={picker} type="file" accept={accept??(build?'.arc':'image/png,image/jpeg')}
      multiple={multiple} disabled={busy} onChange={event=>{
        receive(event.currentTarget.files)
        event.currentTarget.value=''
      }}/>
    <button type="button" className={'file-drop'+(over?' over':'')+(hint?'':' compact')+(className?' '+className:'')}
      aria-label={icon?title:undefined} title={icon?title:undefined}
      disabled={busy} onClick={()=>picker.current?.click()}
       onDragOver={event=>{if(event.dataTransfer.types.includes('Files')){event.preventDefault();event.stopPropagation();if(!busy)setOver(true)}}}
      onDragLeave={()=>setOver(false)}
       onDrop={event=>{if(event.dataTransfer.files.length){event.preventDefault();event.stopPropagation();setOver(false);receive(event.dataTransfer.files)}}}>
      {hint&&<svg aria-hidden="true" width="26" height="26" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
        <path d="M12 15V3m-5 5 5-5 5 5M4 14v4q0 3 3 3h10q3 0 3-3v-4"/>
      </svg>}
      {icon||<span>{title}</span>}
      {hint&&<><small>{hint}</small><strong>{actionLabel??(multiple?t('Choose files','Вибрати файли'):t('Choose file','Вибрати файл'))}</strong></>}
    </button>
  </>
}

type ListingLanguage='en'|'uk'
type ListingText={title:string;description:string}

export function ListingFields({en,uk,locale,select}:{en:ListingText;uk:ListingText;locale:ListingLanguage;select:(locale:ListingLanguage)=>void}){
  const [draft,setDraft]=useState({en,uk})
  const translated=locale==='uk'
  const other=translated?'en':'uk'
  const {title,description}=draft[locale]
  function edit(field:keyof ListingText,value:string){
    setDraft(current=>({...current,[locale]:{...current[locale],[field]:value}}))
  }
  const count=(value:string,max:number)=>{
    const n=new TextEncoder().encode(value.trim()).length
    return <small className={n>max?'excess':''}>{n} / {max} {t('bytes','Б')}</small>
  }
  return <section className="listing-fields">
    <div className="listing-language" role="group" aria-label={t('Listing language','Мова лістингу')}>
      <button type="button" lang="en" aria-pressed={!translated} onClick={()=>select('en')}>English</button>
      <button type="button" lang="uk" aria-pressed={translated} onClick={()=>select('uk')}>Українська</button>
      <small>{translated?t('Optional','Необов’язково'):t('Default','Основна')}</small>
    </div>
    <input type="hidden" name={translated?'title_en':'title'} value={draft[other].title}/>
    <input type="hidden" name={translated?'description_en':'description'} value={draft[other].description}/>
    <label>{t('Game title','Назва гри')}{count(title,translated?47:31)}
      <input name={translated?'title':'title_en'} lang={locale} value={title} onChange={e=>edit('title',e.target.value)}
        placeholder={translated?'Назва гри':'Game title'} required={!translated} maxLength={96}/>
    </label>
    <label>{t('Description','Опис')}{count(description,4000)}
      <textarea name={translated?'description':'description_en'} lang={locale} value={description} onChange={e=>edit('description',e.target.value)}
        placeholder={translated?'Про що гра і як у неї грати?':'What is the game about? How do you play?'} maxLength={4000}/>
    </label>
  </section>
}
