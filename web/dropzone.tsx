import {ByteLimit,utf8Bytes} from './utf8-limit'
import {useId,useRef,useState} from 'react'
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
  uploadAction?: (open:()=>void)=>ReactNode
}

export function Dropzone({title,hint,busy,build,accept,actionLabel,className,multiple,icon,onFiles,uploadAction}:Props){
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
    {uploadAction?.(()=>picker.current?.click())}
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

export function ListingFields({en,uk,locale,select,category,disabled,onDirty}:{en:ListingText;uk:ListingText;locale:ListingLanguage;
  disabled:boolean;onDirty:(changed:boolean)=>void;
  select:(locale:ListingLanguage)=>void;category:ReactNode}){
  // The keyed editor keeps its own baseline while SDK polling refreshes other fields.
  const [original]=useState({en,uk})
  const [draft,setDraft]=useState(original)
  const [open,setOpen]=useState<Partial<Record<`${ListingLanguage}:${keyof ListingText}`,boolean>>>({})
  const translated=locale==='uk'
  const fieldId=useId()
  function field(key:keyof ListingText){
    const editing=open[`${locale}:${key}`]
    const label=key==='title'?t('Game title','Назва гри'):t('Description','Опис')
    const id=fieldId+'-'+key
    const limitId=id+'-limit'
    const value=draft[locale][key]
    const bytes=utf8Bytes(value.trim())
    const limit=key==='title'?(translated?47:31):4000
    function edit(value:string){
      const next={...draft,[locale]:{...draft[locale],[key]:value}}
      setDraft(next)
      onDirty((['en','uk'] as const).some(lang=>
        next[lang].title.trim()!==original[lang].title.trim()||
        next[lang].description.trim()!==original[lang].description.trim()))
    }
    function cancel(){
      edit(original[locale][key])
      setOpen(old=>({...old,[`${locale}:${key}`]:false}))
    }
    return <div className="listing-value-group" onKeyDown={event=>{
      if(editing&&!disabled&&event.key==='Escape'){event.preventDefault();cancel()}
    }}>
      <div className="listing-field-head">
        {editing?<label htmlFor={id}>{label}</label>:<span>{label}</span>}
        {editing?<span className="listing-edit-actions">
          <ByteLimit id={limitId} bytes={bytes} limit={limit}/>
          <button type="button" className="link" disabled={disabled} onClick={cancel}>{t('Cancel','Скасувати')}</button>
        </span>:
          <button type="button" className="listing-pencil" disabled={disabled} aria-label={t('Edit: ','Редагувати: ')+label}
            onClick={()=>setOpen(old=>({...old,[`${locale}:${key}`]:true}))}>
            <svg aria-hidden="true" viewBox="0 0 24 24"><path d="M12 19h8M5 19l4-1L19 8l-3-3L6 15zM14 7l3 3"/></svg>
          </button>}
      </div>
      {editing?key==='title'
        ?<input autoFocus disabled={disabled} id={id} lang={locale} aria-describedby={limitId} aria-invalid={bytes>limit||undefined} value={value} onChange={e=>edit(e.currentTarget.value)} required={!translated} maxLength={96}/>
        :<textarea autoFocus disabled={disabled} id={id} lang={locale} aria-describedby={limitId} aria-invalid={bytes>limit||undefined} value={value} onChange={e=>edit(e.currentTarget.value)} maxLength={4000}/>
        :<p className="listing-value" lang={locale}>{value||t('Not set','Не вказано')}</p>}
    </div>
  }
  return <div className="listing-fields">
    <div className="listing-language" role="group" aria-label={t('Listing language','Мова лістингу')}>
      <button type="button" lang="en" aria-pressed={!translated} onClick={()=>select('en')}>English</button>
      <button type="button" lang="uk" aria-pressed={translated} onClick={()=>select('uk')}>Українська</button>
    </div>
    <input type="hidden" name="title_en" value={draft.en.title}/>
    <input type="hidden" name="description_en" value={draft.en.description}/>
    <input type="hidden" name="title" value={draft.uk.title}/>
    <input type="hidden" name="description" value={draft.uk.description}/>
    {field('title')}
    {category}
    {field('description')}
  </div>
}
