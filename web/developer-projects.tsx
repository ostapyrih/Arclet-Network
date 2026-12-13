import {useEffect, useState} from 'react'
import type {FormEvent} from 'react'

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

async function project<T>(action:string, fields:Fields={}, signal?:AbortSignal):Promise<{developer?:T; reviewer?:boolean}> {
  const response = await fetch('/api/v1/id/developer', {
    method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify({action,...fields}), signal
  })
  if(response.status===409) throw Error('Дія конфліктує з поточним станом. Перевір ID, поля або чергу рев’ю.')
  if(response.status===401) throw Error('Немає доступу до цієї дії.')
  if(action==='publish'&&response.status===503) throw Error('Випуск через GitHub Actions ще не налаштовано.')
  if(action==='publish'&&response.status===502) throw Error('GitHub не підтвердив запуск. Перевір Actions; повторити можна за 5 хвилин.')
  if(!response.ok) throw Error('Кабінет тимчасово недоступний.')
  return response.json()
}

export function DeveloperProjects({game}:{game:string}) {
  const [detail,setDetail]=useState<ProjectDetail>()
  const [projects,setProjects]=useState<Project[]>([])
  const [queue,setQueue]=useState<Review[]>([])
  const [reviewer,setReviewer]=useState(false)
  const [busy,setBusy]=useState(false)
  const [error,setError]=useState('')
  const [revision,setRevision]=useState(0)
  const [info,setInfo]=useState('')
  const review=location.pathname==='/developer/review/'

  useEffect(()=>{
    const ctrl=new AbortController()
    const failed=(reason:unknown)=>{if(!ctrl.signal.aborted)setError(reason instanceof Error?reason.message:'Немає зв’язку.')}
    if(review){
      project<Review[]>('queue',{},ctrl.signal).then(data=>setQueue(data.developer||[])).catch(failed)
    }else{
      project<Project[]>('list',{},ctrl.signal).then(async data=>{
        if(ctrl.signal.aborted)return
        setReviewer(Boolean(data.reviewer))
        setProjects(data.developer||[])
        if(game&&data.developer?.some(p=>p.game===game)){
          const selected=await project<ProjectDetail>('get',{game},ctrl.signal)
          if(!ctrl.signal.aborted)setDetail(selected.developer)
        }
      }).catch(failed)
    }
    return ()=>ctrl.abort()
  },[game,review,revision])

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

  const status=<>{error&&<p role="alert">{error}</p>}{info&&<p role="status">{info}</p>}</>
  if(review)return <section>
    <a href="/developer/">← Мої ігри</a>
    <h2>Рев’ю</h2>
    <button onClick={()=>setRevision(n=>n+1)}>Оновити</button>
    {status}
    {!queue.length&&!error&&<p>Немає заявок на рев’ю.</p>}
    {queue.map(item=><article key={item.id}>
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
  </section>
  if(game&&!detail)return status
  return <section>
    {status}
    {detail?<><h2>{detail.title}</h2>
      {detail.owned?<form onSubmit={event=>save(event,true)}>
        <label>Назва (українська) <input name="title" defaultValue={detail.title} required maxLength={96}/></label>
        <label>Опис (українська) <textarea name="description" defaultValue={detail.description} maxLength={4000}/></label>
        <label>Назва (англійська) <input name="title_en" defaultValue={detail.title_en} maxLength={96}/></label>
        <label>Опис (англійська) <textarea name="description_en" defaultValue={detail.description_en} maxLength={4000}/></label>
        <button disabled={busy}>Зберегти</button>
      </form>:<p>{detail.description}</p>}
      <div className="developer-images">
        {Object.entries(assetSlots).map(([slot,label])=>detail.assets[slot]&&<figure key={slot}>
          <img src={assetURL(game,detail.assets[slot])} alt={label}/>
          <figcaption>{label}</figcaption>
          {detail.owned&&<button disabled={busy} onClick={()=>void perform(async()=>{
            await project('removeAsset',{game,code:slot})
          })}>Видалити</button>}
        </figure>)}
      </div>
      {detail.owned&&<form onSubmit={uploadAsset}>
        <label>Зображення <select name="slot">{Object.entries(assetSlots).map(([slot,label])=>
          <option key={slot} value={slot}>{label}</option>)}</select></label>
        <label>PNG або JPEG <input type="file" name="image" accept="image/png,image/jpeg" required/></label>
        <button disabled={busy}>Завантажити зображення</button>
      </form>}
      <h3>Приватні збірки</h3>
      <p>Запуск завантаженої збірки в Studio: <code>{`./arclet run ${game}.arc --test-build`}</code></p>
      {detail.owned&&<><p><code>./arclet login</code> · <code>{`./arclet upload games/${game}`}</code></p>
      <form onSubmit={upload}>
        <label>Файл .arc <input type="file" name="build" accept=".arc" required/></label>
        <button disabled={busy}>Завантажити</button>
      </form></>}
      {detail.builds.map(build=><div className="usage-game" key={build.sha512}>
        <strong>{version(build.version)}</strong><span>{build.architectures}</span>
        <a href={buildURL(game,build.sha512)}>Завантажити</a>
        {detail.owned&&<button disabled={busy||detail.submissions.some(s=>s.status==='review'||s.status==='approved')}
          onClick={()=>void perform(async()=>{await project('submit',{game,code:build.sha512})},'Збірку надіслано на рев’ю.')}>Publish</button>}
      </div>)}
      {detail.owned&&<><h3>Заявки</h3>
        <button onClick={()=>setRevision(n=>n+1)}>Оновити</button>
        {detail.submissions.map(s=><p key={s.id}>Заявка №{s.id}: {s.status==='approved'&&s.workflow_failed?'Випуск не вдався':submissionStatus[s.status]}{s.comment&&` — ${s.comment}`}
          {s.status==='published'&&s.wasm_registered!==null&&` · WASM: ${s.wasm_registered?'зареєстровано':'очікує реєстрації'}`}</p>)}
        <h3>Тестувальники</h3>
        <form onSubmit={event=>{
          event.preventDefault()
          const text=String(new FormData(event.currentTarget).get('nick'))
          void perform(async()=>{await project('invite',{game,text})})
        }}>
          <label>Arclet ID <input name="nick" required maxLength={20}/></label>
          <button disabled={busy}>Додати</button>
        </form>
        {detail.testers.map(text=><p key={text}>{text} <button disabled={busy}
          onClick={()=>void perform(async()=>{await project('uninvite',{game,text})})}>Прибрати доступ</button></p>)}
      </>}
    </>:<>
      <h2>Проєкти</h2>
      <p><a href="/developer/cli/">Вхід і сесії CLI</a></p>
      {reviewer&&<p><a href="/developer/review/">Черга рев’ю</a></p>}
      {projects.map(p=><a className="usage-game" key={p.game} href={projectURL(p.game)}><strong>{p.title}</strong><span>{p.game}</span></a>)}
      <form onSubmit={event=>save(event,false)}>
        <h3>Створити гру</h3>
        <label>Game ID <input name="game" required maxLength={27} pattern={'[a-z0-9][a-z0-9_\\-]{0,26}'}/></label>
        <label>Назва <input name="title" required maxLength={96}/></label>
        <button disabled={busy}>Створити гру</button>
      </form>
      {reviewer&&<div><h3>Імпорт зі Store</h3>
        {['ardubreakout','arduventure'].filter(id=>!projects.some(p=>p.game===id)).map(id=>
          <button key={id} disabled={busy} onClick={()=>void perform(async()=>{
            await project('import',{game:id})
            location.assign(projectURL(id))
          })}>Імпортувати {id}</button>)}
      </div>}
    </>}
  </section>
}
