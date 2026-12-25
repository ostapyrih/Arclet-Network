import {pageURL} from './site-hosts'
import {useEffect,useRef,useState} from 'react'
import type {FormEvent} from 'react'
import {developerDocsURL,studioURL} from './developer-docs'
import {t} from './language'
import {utf8Bytes} from './utf8-limit'
import './developer-new-project.css'

type Field='title'|'game'|'description'
type Errors=Partial<Record<Field|'form',string>>
type Fields={game:string;titleEN:string;descriptionEN:string}
type Props={create:(fields:Fields)=>Promise<'created'|'conflict'>;onCreated:(id:string)=>void}

const idPattern=/^[a-z0-9][a-z0-9_-]{0,26}$/
const idFormat=t(
  '1–27 characters: a–z, 0–9, hyphens or underscores. Start with a letter or digit.',
  '1–27 символів: a–z, 0–9, «-» або «_». Почніть із літери чи цифри.')
const titleError=t('Shorten the title to 96 bytes.','Скоротіть назву до 96 байтів.')
const descriptionError=t('Shorten the description to 4,000 bytes.','Скоротіть опис до 4000 байтів.')
function suggestID(title:string){
  const normalized=title.toLowerCase().normalize('NFD').replace(/\p{Diacritic}/gu,'')
  if(/[^\u0000-\u007f]/.test(normalized))return ''
  return normalized.replace(/[^a-z0-9]+/g,'-').replace(/^-|-$/g,'').slice(0,27).replace(/-$/,'')
}
function Glyph({type}:{type:'back'|'arrow'|'docs'|'plus'|'overview'|'builds'|'listing'}){
  const paths={
    back:'M13 8H3m0 0 4-4M3 8l4 4',arrow:'M3 8h10m0 0L9 4m4 4-4 4',docs:'M4 12 12 4M6 4h6v6',
    plus:'M8 3v10M3 8h10',overview:'M2.5 6h11M6 6v7',builds:'M8 11V2m0 0L5 5m3-3 3 3M3 10v3h10v-3',listing:'M5.5 6h5m-5 3h5'
  }
  return <svg viewBox="0 0 16 16" aria-hidden="true" fill="none" stroke="currentColor" strokeWidth="1.45" strokeLinecap="round" strokeLinejoin="round">
    {type==='overview'&&<rect x="2.5" y="2.5" width="11" height="11" rx="1.5"/>}
    {type==='listing'&&<rect x="3" y="2.5" width="10" height="11" rx="1.4"/>}
    <path d={paths[type]}/>
  </svg>
}

export function NewProject({create,onCreated}:Props){
  const [title,setTitle]=useState('')
  const [id,setID]=useState('')
  const [description,setDescription]=useState('')
  const [busy,setBusy]=useState(false)
  const [errors,setErrors]=useState<Errors>({})
  const [expanded,expand]=useState(false)
  const manualID=useRef(false)
  const submitting=useRef(false)
  const alive=useRef(true)
  const focus=useRef<Field|'form'|undefined>(undefined)
  const titleField=useRef<HTMLInputElement>(null)
  const idField=useRef<HTMLInputElement>(null)
  const descriptionField=useRef<HTMLTextAreaElement>(null)
  const formError=useRef<HTMLParagraphElement>(null)
  useEffect(()=>{
    alive.current=true
    return ()=>{alive.current=false}
  },[])
  useEffect(()=>{
    if(busy||!focus.current)return
    const target={title:titleField,game:idField,description:descriptionField,form:formError}[focus.current]
    target.current?.focus()
    focus.current=undefined
  },[busy,errors])

  function clear(field:Field){
    setErrors(current=>current[field]||current.form?{...current,[field]:undefined,form:undefined}:current)
  }
  async function submit(event:FormEvent<HTMLFormElement>){
    event.preventDefault()
    if(submitting.current)return
    const titleEN=title.trim(), descriptionEN=description.trim()
    const issues:Errors={}
    if(!titleEN)issues.title=t('Enter the English title.','Введіть назву англійською.')
    else if(utf8Bytes(titleEN)>96)issues.title=titleError
    else if(titleEN.includes('\0'))issues.title=t('Remove the invalid character in the title.','Приберіть недопустимий символ у назві.')
    if(!id)issues.game=t('Enter the Game ID.','Введіть ID гри.')
    else if(!idPattern.test(id))issues.game=idFormat
    if(utf8Bytes(descriptionEN)>4000)issues.description=descriptionError
    else if(descriptionEN.includes('\0'))issues.description=t('Remove the invalid character in the description.','Приберіть недопустимий символ в описі.')
    const first=(['title','game','description'] as const).find(field=>issues[field])
    if(first){
      if(issues.description)expand(true)
      focus.current=first
      setErrors(issues)
      return
    }
    submitting.current=true
    setBusy(true)
    setErrors({})
    try{
      const result=await create({game:id,titleEN,descriptionEN})
      if(!alive.current)return
      if(result==='conflict'){
        focus.current='game'
        setErrors({game:t('This Game ID is unavailable. Try a different one.','Цей ID недоступний. Спробуйте інший.')})
      }else onCreated(id)
    }catch(error){
      if(alive.current){
        focus.current='form'
        setErrors({form:error instanceof TypeError?t('Could not connect. Try again.','Не вдалося з’єднатися. Спробуйте ще раз.'):
          error instanceof Error?error.message:t('Could not create the project. Try again.','Не вдалося створити проєкт. Спробуйте ще раз.')})
      }
    }finally{
      submitting.current=false
      if(alive.current)setBusy(false)
    }
  }

  return <div className="new-project">
    <a className="new-project-back" href={pageURL('/developer/')}><Glyph type="back"/>{t('All projects','Усі проєкти')}</a>
    <header className="new-project-heading">
      <div className="developer-workspace-links">
        <span className="release-workspace">{t('Developer Console','Кабінет розробника')}</span>
        <a className="developer-docs-link" href={developerDocsURL}>{t('Docs','Документація')}<Glyph type="docs"/></a>
        <a className="developer-docs-link" href={studioURL}>Arclet Studio</a>
      </div>
      <h1 id="new-project-title">{t('New project','Новий проєкт')}</h1>
      <p>{t('Give your game a title and an ID. Add a build and Store listing later.','Дайте грі назву та ID. Збірку й лістинг додасте пізніше.')}</p>
    </header>
    <div className="new-project-grid">
      <form className="new-project-card" aria-labelledby="new-project-title" aria-busy={busy||undefined} noValidate onSubmit={submit}>
        <fieldset disabled={busy}>
          <div className="new-project-field">
            <label htmlFor="create-game-title">{t('English title','Назва англійською')}</label>
            <input id="create-game-title" ref={titleField} name="title_en" lang="en"
              placeholder={t('e.g. Moon Drift','Наприклад, Moon Drift')} autoComplete="off" required
              value={title} aria-invalid={!!errors.title||undefined} aria-describedby={errors.title?'create-title-error':undefined}
              onChange={event=>{
                const next=event.target.value
                setTitle(next);clear('title')
                if(!manualID.current){setID(suggestID(next));clear('game')}
              }}/>
            {errors.title&&<p id="create-title-error" className="new-project-error" role="alert">{errors.title}</p>}
          </div>
          <div className="new-project-field">
            <label htmlFor="create-game-id">{t('Game ID','ID гри')}</label>
            <input id="create-game-id" ref={idField} name="game" placeholder="moon-drift" spellCheck={false}
              autoCorrect="off" autoCapitalize="none" autoComplete="off" required value={id}
              aria-invalid={!!errors.game||undefined}
              aria-describedby={errors.game?'create-id-error create-id-contract':'create-id-format create-id-contract'}
              onChange={event=>{manualID.current=true;setID(event.target.value);clear('game')}}
              onBlur={()=>{
                if(!submitting.current&&id&&!idPattern.test(id))setErrors(current=>({...current,game:idFormat}))
              }}/>
            {errors.game?<p id="create-id-error" className="new-project-error" role="alert">{errors.game}</p>:
              <p id="create-id-format" className="new-project-note">{idFormat}</p>}
            <p id="create-id-contract" className="new-project-note">{t('Use the same ','ID має збігатися з полем ')}
              <code>id</code>{t(' as in ',' у ')}<code>game.json</code>{t('. You can’t change it after creation.','. Після створення його не можна змінити.')}</p>
          </div>
          <details className="new-project-optional" open={expanded} onToggle={event=>expand(event.currentTarget.open)}>
            <summary><Glyph type="plus"/>{t('Add description','Додати опис')}<small>{t('Optional','Необов’язково')}</small></summary>
            <label htmlFor="create-game-description">{t('English description','Опис англійською')}</label>
            <textarea id="create-game-description" ref={descriptionField} name="description_en" lang="en"
              placeholder={t('A short description of the game…','Коротко про гру…')} value={description}
              aria-invalid={!!errors.description||undefined} aria-describedby={errors.description?'create-description-error':undefined}
              onChange={event=>{setDescription(event.target.value);clear('description')}}/>
            {errors.description&&<p id="create-description-error" className="new-project-error" role="alert">{errors.description}</p>}
          </details>
          {errors.form&&<p ref={formError} className="new-project-error" role="alert" tabIndex={-1}>{errors.form}</p>}
          <div className="new-project-actions">
            <p className="new-project-note">{t('Creating a project does not publish the game.','Створення не публікує гру.')}</p>
            <button type="submit" className="release-action primary">{busy?t('Creating…','Створюємо…'):t('Create project','Створити проєкт')}<Glyph type="arrow"/></button>
          </div>
        </fieldset>
      </form>
      <aside className="new-project-card new-project-next" aria-labelledby="create-next-title">
        <h2 id="create-next-title">{t('After creation','Після створення')}</h2>
        <ol>
          <li><span><Glyph type="overview"/></span><div><b>{t('Overview','Огляд')}</b><p>{t('Your project opens in the Developer Console.','Відкриється проєкт у Кабінеті розробника.')}</p></div></li>
          <li><span><Glyph type="builds"/></span><div><b>{t('Builds','Збірки')}</b><p>{t('Upload a build when it’s ready.','Завантажте збірку, коли вона буде готова.')}</p></div></li>
          <li><span><Glyph type="listing"/></span><div><b>{t('Store listing','Лістинг')}</b><p>{t('Choose a category and add media before submitting for review.','Виберіть категорію та додайте матеріали перед поданням на розгляд.')}</p></div></li>
        </ol>
      </aside>
    </div>
  </div>
}
