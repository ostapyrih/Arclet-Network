import {useEffect, useState} from 'react'
import type {FormEvent, ReactNode} from 'react'

type Project = {game:string; title:string; description:string; owned:boolean}
type Build = {sha512:string; version:number; bytes:number; architectures:string}
type Submission = {id:number; sha512:string; status:'review'|'changes'|'approved'|'published'; comment:string; wasm_registered:boolean|null; workflow_run:number|null; workflow_failed:boolean}
type Listing = {title_en:string; description_en:string; assets:Record<string,string>}
type ProjectDetail = Project & Listing & {builds:Build[]; submissions:Submission[]; testers:string[]}
type Review = Build & Listing & {id:number; project:string; title:string; description:string; nick:string; status:'review'|'approved'; dispatch_at:string|null; workflow_run:number|null; workflow_failed:boolean}
type Fields = Record<string, string | number>

const projectURL = (game:string) => `/developer/games/${encodeURIComponent(game)}/`
const buildURL = (game:string, hash='') => `/api/v1/developer/builds/${encodeURIComponent(game)}${hash?'/'+hash:''}`
const assetURL = (game:string, key:string) => `/api/v1/developer/assets/${encodeURIComponent(game)}/${encodeURIComponent(key)}`
const assetSlots = {cover:'Обкладинка',screen1:'Скриншот 1',screen2:'Скриншот 2',screen3:'Скриншот 3',screen4:'Скриншот 4'}
const version = (value:number) => [value>>16,value>>8&255,value&255].join('.')
const submissionStatus = {review:'На рев’ю', changes:'Потрібні зміни', approved:'Випуск через GitHub Actions', published:'Опубліковано'}
const actionsURL = (run:number|null) => `https://github.com/ostapyrih/Arclet-Store/actions/${run?`runs/${run}`:'workflows/publish.yml'}`
const existingGames = {ardubreakout:'ArduBreakout', arduventure:'Arduventure'}

async function project<T>(action:string, fields:Fields={}, signal?:AbortSignal):Promise<{developer?:T; reviewer?:boolean}> {
  const response = await fetch('/api/v1/id/developer', {
    method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify({action,...fields}), signal
  })
  if(response.status===409) throw Error(action==='import'?'Для цієї гри вже існує проєкт.':'Дія конфліктує з поточним станом. Перевір ID, поля або чергу рев’ю.')
  if(response.status===401) throw Error('Немає доступу до цієї дії.')
  if(action==='publish'&&response.status===503) throw Error('Випуск через GitHub Actions ще не налаштовано.')
  if(action==='publish'&&response.status===502) throw Error('GitHub не підтвердив запуск. Перевір Actions; повторити можна за 5 хвилин.')
  if(!response.ok) throw Error('Кабінет тимчасово недоступний.')
  return response.json()
}

export function DeveloperProjects({game,usage}:{game:string;usage:ReactNode}) {
  const [detail,setDetail]=useState<ProjectDetail>()
  const [projects,setProjects]=useState<Project[]>([])
  const [queue,setQueue]=useState<Review[]>([])
  const [reviewer,setReviewer]=useState(false)
  const [busy,setBusy]=useState(false)
  const [error,setError]=useState('')
  const [revision,setRevision]=useState(0)
  const [info,setInfo]=useState('')
  const [loaded,setLoaded]=useState(false)
  const path=location.pathname
  const review=path==='/developer/review/'
  const analytics=path==='/developer/usage/'
  const creating=path==='/developer/new/'
  const connecting=path==='/developer/existing/'
  const view=new URLSearchParams(location.search).get('view')

  useEffect(()=>{
    const ctrl=new AbortController()
    const failed=(reason:unknown)=>{if(!ctrl.signal.aborted)setError(reason instanceof Error?reason.message:'Немає зв’язку.')}
    if(review){
      project<Review[]>('queue',{},ctrl.signal).then(data=>{
        if(!ctrl.signal.aborted){
          setQueue(data.developer||[])
          setLoaded(true)
        }
      }).catch(failed)
    }else{
      project<Project[]>('list',{},ctrl.signal).then(async data=>{
        if(ctrl.signal.aborted)return
        setReviewer(Boolean(data.reviewer))
        setProjects(data.developer||[])
        if(game&&view!=='usage'&&data.developer?.some(p=>p.game===game)){
          const selected=await project<ProjectDetail>('get',{game},ctrl.signal)
          if(!ctrl.signal.aborted)setDetail(selected.developer)
        }
        if(!ctrl.signal.aborted)setLoaded(true)
      }).catch(failed)
    }
    return ()=>ctrl.abort()
  },[game,review,view,revision])

  async function perform(action:()=>Promise<void>, message='Збережено.') {
    if(busy)return
    setBusy(true)
    setError('')
    setInfo('')
    try{
      await action()
      setInfo(message)
      setRevision(n=>n+1)
    }catch(reason){
      setError(reason instanceof Error?reason.message:'Немає зв’язку.')
    }finally{
      setBusy(false)
    }
  }

  function save(event:FormEvent<HTMLFormElement>, editing:boolean){
    event.preventDefault()
    const fields=new FormData(event.currentTarget)
    const id=editing?game:String(fields.get('game'))
    void perform(async()=>{
      const values = {
        text:String(fields.get('title')), detail:String(fields.get('description')||''),
        titleEN:String(fields.get('title_en')||''), descriptionEN:String(fields.get('description_en')||'')
      }
      const bytes = new TextEncoder()
      if(bytes.encode(values.text.trim()).length>96||bytes.encode(values.titleEN.trim()).length>96||
        bytes.encode(values.detail.trim()).length>4000||bytes.encode(values.descriptionEN.trim()).length>4000){
        throw Error('Скороти назву або опис.')
      }
      await project(editing?'edit':'create',{game:id,...values})
      if(!editing)location.assign(projectURL(id))
    })
  }

  function upload(event:FormEvent<HTMLFormElement>){
    event.preventDefault()
    const form=event.currentTarget
    const file=new FormData(form).get('build')
    if(!(file instanceof File)||!file.size||file.size>2*1024*1024){
      setError('Вибери файл .arc розміром до 2 МіБ.')
      return
    }
    void perform(async()=>{
      const response=await fetch(buildURL(game),{method:'POST',headers:{'Content-Type':'application/octet-stream'},body:file})
      if(!response.ok)throw Error((await response.text()).trim())
      form.reset()
    },'Збірку збережено.')
  }

  function uploadAsset(event:FormEvent<HTMLFormElement>){
    event.preventDefault()
    const form=event.currentTarget
    const fields=new FormData(form)
    const file=fields.get('image')
    if(!(file instanceof File)||!file.size||file.size>1024*1024){
      setError('Вибери PNG або JPEG розміром до 1 МіБ.')
      return
    }
    void perform(async()=>{
      const response=await fetch(assetURL(game,String(fields.get('slot'))),{
        method:'POST',headers:{'Content-Type':'application/octet-stream'},body:file
      })
      if(!response.ok)throw Error((await response.text()).trim())
      form.reset()
    },'Зображення збережено.')
  }

  const status=<>{error&&<p className="dev-notice" role="alert">{error}</p>}{info&&<p className="dev-notice" role="status">{info}</p>}</>
  const home=<a className="dev-back" href="/developer/">← Проєкти</a>
  const toolbar=<nav className="dev-nav" aria-label="Кабінет розробника">
    <a href="/developer/" aria-current={!analytics?'page':undefined}>Проєкти</a>
    <a href="/developer/usage/" aria-current={analytics?'page':undefined}>Аналітика</a>
    {reviewer&&<a href="/developer/review/">Черга рев’ю</a>}
    <a href="/developer/cli/">Доступ CLI</a>
  </nav>
  if(analytics)return <>{toolbar}{usage}</>
  if(review)return <div className="dev-panel">
    {home}
    <header className="dev-heading">
      <h2>Черга рев’ю</h2>
      <button className="dev-secondary" onClick={()=>setRevision(n=>n+1)}>Оновити</button>
    </header>
    {status}
    {!loaded&&!error&&<p>Завантаження…</p>}
    {loaded&&!queue.length&&!error&&<p>Немає заявок на рев’ю.</p>}
    {queue.map(item=><article className="dev-review" key={item.id}>
      <h3>{item.title} · {version(item.version)}</h3>
      <p>{item.project} · {item.nick} · {item.architectures}</p>
      <p>{item.description}</p>
      {item.title_en&&<p lang="en">{item.title_en}</p>}
      {item.description_en&&<p lang="en">{item.description_en}</p>}
      <div className="developer-images">
        {Object.entries(assetSlots).map(([slot,label])=>item.assets[slot]&&
          <img key={slot} src={assetURL(item.project,item.assets[slot])} alt={label}/>)}
      </div>
      <p><a href={buildURL(item.project,item.sha512)}>Завантажити збірку</a></p>
      <p>Перевір у Studio: <code>{`./arclet run ${item.project}.arc --test-build`}</code></p>
      {item.status==='review'&&<form onSubmit={event=>{
        event.preventDefault()
        const comment=String(new FormData(event.currentTarget).get('comment'))
        void perform(async()=>{await project('changes',{job:item.id,detail:comment})},'Повернуто на доопрацювання.')
      }}>
        <label>Зауваження <textarea name="comment" maxLength={500} required/></label>
        <button disabled={busy}>Потрібні зміни</button>
      </form>}
      {item.status==='approved'&&<p><a href={actionsURL(item.workflow_run)}>
        {item.workflow_failed?'Випуск не вдався — журнал GitHub Actions':'Статус у GitHub Actions'}
      </a></p>}
      <button disabled={busy||(item.status==='approved'&&!item.workflow_failed&&
        (item.workflow_run!==null||!!item.dispatch_at&&Date.now()-Date.parse(item.dispatch_at)<300_000))}
        onClick={()=>void perform(async()=>{await project('publish',{job:item.id})},'Випуск надіслано в GitHub Actions.')}>
        {item.status==='review'?'Опублікувати':'Повторити випуск'}
      </button>
    </article>)}
  </div>
  if(game){
    if(!loaded)return <div className="dev-panel">{home}{status}{!error&&<p>Завантаження проєкту…</p>}</div>
    const entry=projects.find(p=>p.game===game)
    const tab=!entry||view==='usage'?'usage':entry.owned&&(view==='listing'||view==='access')?view:'builds'
    const tabs=entry?.owned?[['builds','Збірки'],['listing','Сторінка в Store'],['access','Тестувальники'],['usage','Аналітика']]:[['builds','Збірки'],['usage','Аналітика']]
    return <>
      <header className="dev-panel dev-project-heading">
        {home}
        <h2>{entry?.title||game}</h2>
        {entry&&<p className="dev-id">{game} · {entry.owned?'Власник проєкту':'Тестувальник'}</p>}
        {entry&&<nav className="dev-nav" aria-label="Розділи проєкту">
          {tabs.map(([id,label])=><a key={id} href={projectURL(game)+(id==='builds'?'':`?view=${id}`)}
            aria-current={tab===id?'page':undefined}>{label}</a>)}
        </nav>}
      </header>
      {status}
      {tab==='usage'?usage:detail&&<div className="dev-panel">
      {tab==='listing'&&<>
      <h3>Сторінка в Store</h3>
      <p>Ці зміни потраплять у Store після рев’ю наступної збірки.</p>
      <form className="dev-form" onSubmit={event=>save(event,true)}>
        <div className="dev-fields"><div>
        <label>Назва (українська) <input name="title" defaultValue={detail.title} required maxLength={96}/></label>
        <label>Опис (українська) <textarea name="description" defaultValue={detail.description} maxLength={4000}/></label>
        </div><div>
        <label>Назва (англійська) <input name="title_en" defaultValue={detail.title_en} maxLength={96}/></label>
        <label>Опис (англійська) <textarea name="description_en" defaultValue={detail.description_en} maxLength={4000}/></label>
        </div></div>
        <button disabled={busy}>Зберегти</button>
      </form>
      <h3>Зображення</h3>
      <div className="developer-images">
        {Object.entries(assetSlots).map(([slot,label])=>detail.assets[slot]&&<figure key={slot}>
          <img src={assetURL(game,detail.assets[slot])} alt={label}/>
          <figcaption>{label}</figcaption>
          {detail.owned&&<button disabled={busy} onClick={()=>void perform(async()=>{
            await project('removeAsset',{game,code:slot})
          })}>Видалити</button>}
        </figure>)}
      </div>
      <form className="dev-form" onSubmit={uploadAsset}>
        <label>Зображення <select name="slot">{Object.entries(assetSlots).map(([slot,label])=>
          <option key={slot} value={slot}>{label}</option>)}</select></label>
        <label>PNG або JPEG <input type="file" name="image" accept="image/png,image/jpeg" required/></label>
        <button disabled={busy}>Завантажити зображення</button>
      </form>
      </>}
      {tab==='builds'&&<>
      <h3>Приватні збірки</h3>
      {detail.owned&&<form className="dev-form" onSubmit={upload}>
        <label>Файл .arc, до 2 МіБ <input type="file" name="build" accept=".arc" required/></label>
        <button disabled={busy}>Додати збірку</button>
      </form>}
      <details className="dev-help"><summary>Команди SDK і Studio</summary>
        {detail.owned&&<code>{`./arclet login\n./arclet upload games/${game}`}</code>}
        <code>{`./arclet run ${game}.arc --test-build`}</code>
      </details>
      {!detail.builds.length&&<p>Збірок ще немає.</p>}
      {detail.builds.map(build=><div className="usage-game" key={build.sha512}>
        <strong>{version(build.version)}</strong><span>{build.architectures}</span>
        <a href={buildURL(game,build.sha512)}>Завантажити</a>
        {detail.owned&&<button disabled={busy||detail.submissions.some(s=>s.status==='review'||s.status==='approved')}
           onClick={()=>void perform(async()=>{await project('submit',{game,code:build.sha512})},'Збірку надіслано на рев’ю.')}>Подати на рев’ю</button>}
      </div>)}
       {detail.owned&&detail.submissions.length>0&&<>
         <header className="dev-heading"><h3>Заявки на рев’ю</h3>
           <button className="dev-secondary" onClick={()=>setRevision(n=>n+1)}>Оновити</button></header>
        {detail.submissions.map(s=><p key={s.id}>Заявка №{s.id}: {s.status==='approved'&&s.workflow_failed?'Випуск не вдався':submissionStatus[s.status]}{s.comment&&` — ${s.comment}`}
          {s.status==='published'&&s.wasm_registered!==null&&` · WASM: ${s.wasm_registered?'зареєстровано':'очікує реєстрації'}`}</p>)}
       </>}
       </>}
       {tab==='access'&&<><h3>Тестувальники</h3>
         <p>Запрошені гравці можуть завантажувати приватні збірки.</p>
         <form className="dev-form" onSubmit={event=>{
          event.preventDefault()
          const text=String(new FormData(event.currentTarget).get('nick'))
          void perform(async()=>{await project('invite',{game,text})})
        }}>
          <label>Arclet ID <input name="nick" required maxLength={20}/></label>
           <button disabled={busy}>Запросити</button>
         </form>
         {!detail.testers.length&&<p>Запрошень ще немає.</p>}
         {detail.testers.map(text=><p key={text}>{text} <button disabled={busy}
           className="dev-secondary" onClick={()=>void perform(async()=>{await project('uninvite',{game,text})})}>Прибрати доступ</button></p>)}
       </>}
    </div>}
    </>
  }
  if(creating)return <div className="dev-panel">
    {home}
    <h2>Новий проєкт</h2>
    {status}
    <form className="dev-form" onSubmit={event=>save(event,false)}>
        <label>Назва гри <input name="title" required maxLength={96}/></label>
        <label>Game ID <input name="game" required maxLength={27} pattern={'[a-z0-9][a-z0-9_\\-]{0,26}'}/></label>
        <button disabled={busy}>Створити проєкт</button>
      </form>
      {reviewer&&<div className="dev-help"><h3>Гра вже є в Store?</h3>
        <p>Для наявної гри можна відкрити приватний проєкт із її поточним Game ID.</p>
        <a href="/developer/existing/">Підключити наявну гру →</a>
      </div>}
    </div>
  if(connecting){
    const available=Object.entries(existingGames).filter(([id])=>!projects.some(p=>p.game===id))
    return <div className="dev-panel">
      <a className="dev-back" href="/developer/new/">← Новий проєкт</a>
      <h2>Підключити наявну гру</h2>
      <p>Відкрий приватний проєкт для гри з Arclet Store. Game ID, авторство й ліцензія збережуться. Нову збірку завантажиш окремо.</p>
      {status}
      {!loaded&&!error&&<p>Завантаження…</p>}
      {loaded&&!reviewer&&<p>Дія доступна лише рев’юерам.</p>}
      {loaded&&reviewer&&(available.length?
        <form className="dev-form" onSubmit={event=>{
          event.preventDefault()
          const id=String(new FormData(event.currentTarget).get('existing'))
          void perform(async()=>{await project('import',{game:id});location.assign(projectURL(id))})
        }}>
          <label>Гра зі Store <select name="existing" required defaultValue="">
            <option value="" disabled>Обери гру</option>
            {available.map(([id,title])=><option key={id} value={id}>{title}</option>)}
          </select></label>
          <button disabled={busy}>Створити приватний проєкт</button>
        </form>:<p>Усі доступні ігри вже підключено.</p>)}
    </div>
  }
  return <>
    {toolbar}
    <div className="dev-panel">
      <header className="dev-heading"><h2>Твої проєкти</h2><a className="cta" href="/developer/new/">Новий проєкт</a></header>
      {status}
      {!loaded&&!error&&<p>Завантаження…</p>}
      {loaded&&!projects.length&&<div className="dev-empty"><h3>Тут будуть твої ігри</h3>
        <p>Створи проєкт, додай приватну збірку й подай її на рев’ю, коли вона буде готова.</p>
      </div>}
      <div className="dev-cards">{projects.map(p=><a key={p.game} href={projectURL(p.game)}>
        <strong>{p.title}</strong><span className="dev-id">{p.game}</span><small>{p.owned?'Власник':'Тестувальник'}</small>
      </a>)}</div>
    </div>
  </>
}
