import {useEffect, useState} from 'react'
import type {FormEvent, ReactNode} from 'react'

type Project = {game:string; title:string; description:string; owned:boolean}
type Build = {sha512:string; version:number; bytes:number; architectures:string; original_release?:boolean}
type Submission = {id:number; sha512:string; status:'review'|'changes'|'approved'|'published'; comment:string; wasm_registered:boolean|null; workflow_run:number|null; workflow_failed:boolean}
type Listing = {title_en:string; description_en:string; assets:Record<string,string>}
type ProjectDetail = Project & Listing & {builds:Build[]; submissions:Submission[]; testers:string[]}
type Review = Build & Listing & {id:number; project:string; title:string; description:string; nick:string; status:'review'|'approved'; dispatch_at:string|null; workflow_run:number|null; workflow_failed:boolean}
type Fields = Record<string, string | number>

const projectURL = (game:string) => `/developer/games/${encodeURIComponent(game)}/`
const buildURL = (game:string, hash='') => `/api/v1/developer/builds/${encodeURIComponent(game)}${hash?'/'+hash:''}`
const assetURL = (game:string, key:string) => `/api/v1/developer/assets/${encodeURIComponent(game)}/${encodeURIComponent(key)}`
const assetSlots = {cover:'Cover',screen1:'Screenshot 1',screen2:'Screenshot 2',screen3:'Screenshot 3',screen4:'Screenshot 4'}
const version = (value:number) => [value>>16,value>>8&255,value&255].join('.')
const submissionStatus = {review:'In review', changes:'Changes requested', approved:'Publishing via GitHub Actions', published:'Published'}
const actionsURL = (run:number|null) => `https://github.com/ostapyrih/Arclet-Store/actions/${run?`runs/${run}`:'workflows/publish.yml'}`

async function project<T>(action:string, fields:Fields={}, signal?:AbortSignal):Promise<{developer?:T; reviewer?:boolean}> {
  const response = await fetch('/api/v1/id/developer', {
    method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify({action,...fields}), signal
  })
  if(response.status===409) throw Error('This action conflicts with the current state. Check the Game ID, fields, or review status.')
  if(response.status===401||response.status===403) throw Error('You do not have access to this action.')
  if(action==='publish'&&response.status===503) throw Error('Publishing via GitHub Actions is not configured.')
  if(action==='publish'&&response.status===502) throw Error('GitHub did not confirm the run. Check Actions; you can retry in 5 minutes.')
  if(!response.ok) throw Error('The Developer Console is temporarily unavailable.')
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
  const view=new URLSearchParams(location.search).get('view')

  useEffect(()=>{
    const ctrl=new AbortController()
    const failed=(reason:unknown)=>{if(!ctrl.signal.aborted)setError(reason instanceof Error?reason.message:'Connection unavailable.')}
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

  async function perform(action:()=>Promise<void>, message='Saved.') {
    if(busy)return
    setBusy(true)
    setError('')
    setInfo('')
    try{
      await action()
      setInfo(message)
      setRevision(n=>n+1)
    }catch(reason){
      setError(reason instanceof Error?reason.message:'Connection unavailable.')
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
        text:String(fields.get('title')||''), detail:String(fields.get('description')||''),
        titleEN:String(fields.get('title_en')||''), descriptionEN:String(fields.get('description_en')||'')
      }
      const bytes = new TextEncoder()
      if(bytes.encode(values.text.trim()).length>96||bytes.encode(values.titleEN.trim()).length>96||
        bytes.encode(values.detail.trim()).length>4000||bytes.encode(values.descriptionEN.trim()).length>4000){
        throw Error('Shorten the title or description.')
      }
      await project(editing?'edit':'create',{game:id,...values})
      if(!editing)location.assign(projectURL(id))
    })
  }

  function upload(event:FormEvent<HTMLFormElement>){
    event.preventDefault()
    const form=event.currentTarget
    const file=new FormData(form).get('build')
    if(!(file instanceof File)||!file.size){
      setError('Choose a nonempty .arc file.')
      return
    }
    void perform(async()=>{
      const response=await fetch(buildURL(game),{method:'POST',headers:{'Content-Type':'application/octet-stream'},body:file})
      if(!response.ok)throw Error((await response.text()).trim())
      form.reset()
    },'Build uploaded.')
  }

  function uploadAsset(event:FormEvent<HTMLFormElement>){
    event.preventDefault()
    const form=event.currentTarget
    const fields=new FormData(form)
    const file=fields.get('image')
    if(!(file instanceof File)||!file.size||file.size>1024*1024){
      setError('Choose a PNG or JPEG file up to 1 MiB.')
      return
    }
    void perform(async()=>{
      const response=await fetch(assetURL(game,String(fields.get('slot'))),{
        method:'POST',headers:{'Content-Type':'application/octet-stream'},body:file
      })
      if(!response.ok)throw Error((await response.text()).trim())
      form.reset()
    },'Image saved.')
  }

  const status=<>{error&&<p className="dev-notice" role="alert">{error}</p>}{info&&<p className="dev-notice" role="status">{info}</p>}</>
  const home=<a className="dev-back" href="/developer/">← Projects</a>
  const toolbar=<nav className="dev-nav" aria-label="Developer Console">
    <a href="/developer/" aria-current={!analytics?'page':undefined}>Projects</a>
    <a href="/developer/usage/" aria-current={analytics?'page':undefined}>Analytics</a>
    {reviewer&&<a href="/developer/review/">Review queue</a>}
    <a href="/developer/cli/">CLI access</a>
  </nav>
  if(analytics)return <>{toolbar}{usage}</>
  if(review)return <div className="dev-panel">
    {home}
    <header className="dev-heading">
      <h2>Review queue</h2>
      <button className="dev-secondary" onClick={()=>setRevision(n=>n+1)}>Refresh</button>
    </header>
    {status}
    {!loaded&&!error&&<p>Loading…</p>}
    {loaded&&!queue.length&&!error&&<p>No submissions to review.</p>}
    {queue.map(item=><article className="dev-review" key={item.id}>
      <h3>{item.title_en||item.title} · {version(item.version)}</h3>
      <p>{item.project} · {item.nick} · {item.architectures}</p>
      <p>{item.description_en||item.description}</p>
      {item.title_en&&item.title&&item.title!==item.title_en&&<p lang="uk">{item.title}</p>}
      {item.description_en&&item.description&&<p lang="uk">{item.description}</p>}
      <div className="developer-images">
        {Object.entries(assetSlots).map(([slot,label])=>item.assets[slot]&&
          <img key={slot} src={assetURL(item.project,item.assets[slot])} alt={label}/>)}
      </div>
      <p><a href={buildURL(item.project,item.sha512)}>Download build</a></p>
      <p>Test in Studio: <code>{`./arclet run ${item.project}.arc --test-build`}</code></p>
      {item.status==='review'&&<form onSubmit={event=>{
        event.preventDefault()
        const comment=String(new FormData(event.currentTarget).get('comment'))
        void perform(async()=>{await project('changes',{job:item.id,detail:comment})},'Changes requested.')
      }}>
        <label>Review feedback <textarea name="comment" maxLength={500} required/></label>
        <button disabled={busy}>Request changes</button>
      </form>}
      {item.status==='approved'&&<p><a href={actionsURL(item.workflow_run)}>
        {item.workflow_failed?'Publish failed — see GitHub Actions logs':'View status in GitHub Actions'}
      </a></p>}
      <button disabled={busy||(item.status==='approved'&&!item.workflow_failed&&
        (item.workflow_run!==null||!!item.dispatch_at&&Date.now()-Date.parse(item.dispatch_at)<300_000))}
        onClick={()=>void perform(async()=>{await project('publish',{job:item.id})},'Release sent to GitHub Actions.')}>
        {item.status==='review'?'Publish to Store':'Retry publishing'}
      </button>
    </article>)}
  </div>
  if(game){
    if(!loaded)return <div className="dev-panel">{home}{status}{!error&&<p>Loading project…</p>}</div>
    const entry=projects.find(p=>p.game===game)
    const tab=!entry||view==='usage'?'usage':entry.owned&&(view==='listing'||view==='access')?view:'builds'
    const tabs=entry?.owned?[['builds','Builds'],['listing','Store listing'],['access','Testers'],['usage','Analytics']]:[['builds','Builds'],['usage','Analytics']]
    return <>
      <header className="dev-panel dev-project-heading">
        {home}
        <h2>{entry?.title||game}</h2>
        {entry&&<p className="dev-id">{game} · {entry.owned?'Project owner':'Tester'}</p>}
        {entry&&<nav className="dev-nav" aria-label="Project sections">
          {tabs.map(([id,label])=><a key={id} href={projectURL(game)+(id==='builds'?'':`?view=${id}`)}
            aria-current={tab===id?'page':undefined}>{label}</a>)}
        </nav>}
      </header>
      {status}
      {tab==='usage'?usage:detail&&<div className="dev-panel">
      {tab==='listing'&&<>
      <h3>Store listing</h3>
      <p>These changes go live when the next build is reviewed and published.</p>
      <form className="dev-form" onSubmit={event=>save(event,true)}>
        <div className="dev-fields"><div>
        <label>English title <input name="title_en" defaultValue={detail.title_en||detail.title} required maxLength={96}/></label>
        <label>English description <textarea name="description_en" defaultValue={detail.description_en} maxLength={4000}/></label>
        </div><div>
        <label>Ukrainian title (optional) <input name="title" lang="uk" defaultValue={detail.title} maxLength={96}/></label>
        <label>Ukrainian description (optional) <textarea name="description" lang="uk" defaultValue={detail.description} maxLength={4000}/></label>
        </div></div>
        <button disabled={busy}>Save listing</button>
      </form>
      <h3>Images</h3>
      <div className="developer-images">
        {Object.entries(assetSlots).map(([slot,label])=>detail.assets[slot]&&<figure key={slot}>
          <img src={assetURL(game,detail.assets[slot])} alt={label}/>
          <figcaption>{label}</figcaption>
          {detail.owned&&<button disabled={busy} onClick={()=>void perform(async()=>{
            await project('removeAsset',{game,code:slot})
          })}>Remove</button>}
        </figure>)}
      </div>
      <form className="dev-form" onSubmit={uploadAsset}>
        <label>Image slot <select name="slot">{Object.entries(assetSlots).map(([slot,label])=>
          <option key={slot} value={slot}>{label}</option>)}</select></label>
        <label>PNG or JPEG <input type="file" name="image" accept="image/png,image/jpeg" required/></label>
        <button disabled={busy}>Upload image</button>
      </form>
      </>}
      {tab==='builds'&&<>
      <h3>Builds</h3>
      {detail.owned&&<form className="dev-form" onSubmit={upload}>
        <label>.arc file <input type="file" name="build" accept=".arc" required/></label>
        <button disabled={busy}>Upload build</button>
      </form>}
      <details className="dev-help"><summary>SDK and Studio commands</summary>
        {detail.owned&&<code>{`./arclet login\n./arclet upload games/${game}`}</code>}
        <code>{`./arclet run ${game}.arc --test-build`}</code>
      </details>
      {!detail.builds.length&&<p>No builds yet.</p>}
      {detail.builds.map(build=><div className="usage-game" key={build.sha512}>
        <strong>{version(build.version)}</strong><span>{build.architectures}</span>
        {build.original_release&&<a href={`/#${encodeURIComponent(game)}`}>Original Store release</a>}
        <a href={buildURL(game,build.sha512)}>Download</a>
        {detail.owned&&!build.original_release&&<button disabled={busy||detail.submissions.some(s=>s.status==='review'||s.status==='approved')}
           onClick={()=>void perform(async()=>{await project('submit',{game,code:build.sha512})},'Build submitted for review.')}>Submit for review</button>}
      </div>)}
       {detail.owned&&detail.submissions.length>0&&<>
         <header className="dev-heading"><h3>Review submissions</h3>
           <button className="dev-secondary" onClick={()=>setRevision(n=>n+1)}>Refresh</button></header>
        {detail.submissions.map(s=><p key={s.id}>Submission #{s.id}: {s.status==='approved'&&s.workflow_failed?'Publishing failed':submissionStatus[s.status]}{s.comment&&` — ${s.comment}`}
          {s.status==='published'&&s.wasm_registered!==null&&` · WASM: ${s.wasm_registered?'registered':'registration pending'}`}</p>)}
       </>}
       </>}
       {tab==='access'&&<><h3>Testers</h3>
         <p>Invited players can download private builds.</p>
         <form className="dev-form" onSubmit={event=>{
          event.preventDefault()
          const text=String(new FormData(event.currentTarget).get('nick'))
          void perform(async()=>{await project('invite',{game,text})})
        }}>
          <label>Arclet ID <input name="nick" required maxLength={20}/></label>
           <button disabled={busy}>Invite</button>
         </form>
         {!detail.testers.length&&<p>No testers invited yet.</p>}
         {detail.testers.map(text=><p key={text}>{text} <button disabled={busy}
           className="dev-secondary" onClick={()=>void perform(async()=>{await project('uninvite',{game,text})})}>Remove access</button></p>)}
       </>}
    </div>}
    </>
  }
  if(creating)return <div className="dev-panel">
    {home}
    <h2>New project</h2>
    {status}
    <form className="dev-form" onSubmit={event=>save(event,false)}>
        <label>English title <input name="title_en" required maxLength={96}/></label>
        <label>English description (optional) <textarea name="description_en" maxLength={4000}/></label>
        <label>Game ID <input name="game" required maxLength={27} pattern={'[a-z0-9][a-z0-9_\\-]{0,26}'}/></label>
        <button disabled={busy}>Create project</button>
      </form>
    </div>
  return <>
    {toolbar}
    <div className="dev-panel">
      <header className="dev-heading"><h2>Your projects</h2><a className="cta" href="/developer/new/">New project</a></header>
      {status}
      {!loaded&&!error&&<p>Loading…</p>}
      {loaded&&!projects.length&&<div className="dev-empty"><h3>No projects yet</h3>
        <p>Create a project, upload a private build, and submit it for review when it is ready.</p>
      </div>}
      <div className="dev-cards">{projects.map(p=><a key={p.game} href={projectURL(p.game)}>
        <strong>{p.title}</strong><span className="dev-id">{p.game}</span><small>{p.owned?'Owner':'Tester'}</small>
      </a>)}</div>
    </div>
  </>
}
