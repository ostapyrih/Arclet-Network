import {useEffect,useState} from 'react'
import {t,language} from './language'
import {formatGameVersion} from './game-version'

export type QueueView={version:number;enabled:boolean;waiting:number;matched_count:number;average_wait_ms:number|null}
type Version={version:number;queue_eligible:boolean;published?:boolean;stage?:string}
const buildLabel=(v:Version)=>formatGameVersion(v.version)+(v.published?' · Store':v.stage==='development'?' · Development':'')

export function MatchQueue({game,versions,queues,refresh,owner}:{owner:boolean;game:string;versions:Version[];queues:QueueView[];refresh:()=>void}){
  const [picked,pick]=useState<number>()
  const eligible=versions.filter(v=>v.queue_eligible||queues.some(q=>q.version===v.version))
  const v=eligible.find(v=>v.version===picked)||eligible[0]
  const q=queues.find(q=>q.version===v?.version)
  return <div className="svc-match-queue">
    {!v?<section className="svc-section svc-empty"><h3>{t('No eligible builds','Немає сумісних збірок')}</h3>
      <p>{t('Register a signed Sessions build with at least two seats and Relay or a registered WASM module.','Зареєструй підписану збірку Sessions принаймні на двох гравців із Relay або зареєстрованим WASM-модулем.')}</p>
      {owner&&<a href="?view=builds#service-test-builds">{t('Open builds','Відкрити збірки')}</a>}</section>:<>
      {eligible.length>1?<label className="svc-queue-build">{t('Build','Збірка')} <select value={v.version} onChange={e=>pick(Number(e.currentTarget.value))}>
        {eligible.map(v=><option key={v.version} value={v.version}>{buildLabel(v)}</option>)}
      </select></label>:<div className="svc-queue-build">{t('Build','Збірка')} <span className="svc-build-pill">{buildLabel(v)}</span></div>}
      <QueueCard key={v.version} game={game} version={v.version} q={q} refresh={refresh} owner={owner}/>
    </>}
  </div>
}

function QueueCard({game,version,q,refresh,owner}:{owner:boolean;game:string;version:number;q?:QueueView;refresh:()=>void}){
  // Keep the new value visible until a fresh usage snapshot confirms it.
  const [pending,setPending]=useState<boolean>()
  const [busy,saving]=useState(false)
  const [error,warn]=useState(false)
  useEffect(()=>{
    if(q&&q.enabled===pending)setPending(undefined)
  },[q,pending])
  async function toggle(enabled:boolean){
    const previous=pending
    saving(true);setPending(enabled);warn(false)
    try{
      const response=await fetch('/api/v1/developer/matchmaking/'+encodeURIComponent(game),{
        method:'POST',headers:{'Content-Type':'application/json'},
        body:JSON.stringify({version,enabled})
      })
      if(!response.ok)throw Error()
      refresh()
    }catch{setPending(previous);warn(true)}
    finally{saving(false)}
  }
  const enabled=pending??q?.enabled??false
  return <section className="svc-section svc-queue-card" aria-busy={busy}>
    <div className="svc-toolbar"><h3>{t('Automatic matchmaking','Автоматична черга')}</h3>
      {owner?<label className="svc-accept">{t('Accept new searches','Приймати гравців')} <input role="switch" type="checkbox" checked={enabled} disabled={busy} onChange={e=>void toggle(e.currentTarget.checked)}/></label>:
        <span>{enabled?t('Accepting searches','Пошук увімкнено'):t('Queue disabled','Чергу вимкнено')}</span>}
    </div>
    {q?<div className="svc-inline-summary svc-queue-stats">
      <span><b>{q.waiting}</b> {t('waiting','у черзі')}</span>
      <span><b>{q.matched_count}</b> {t('rosters assembled','складів зібрано')}</span>
      <span><b>{q.average_wait_ms==null?'—':(q.average_wait_ms/1000).toLocaleString(language,{maximumFractionDigits:1})+' '+t('s','с')}</b> {t('average wait to assignment','середнє очікування')}</span>
    </div>:<p className="svc-muted">{t('No queue configured for this build yet.','Для цієї збірки чергу ще не налаштовано.')}</p>}
    {error&&<p role="alert">{t('Could not update the queue. Try again or refresh the build list.','Не вдалося перемкнути чергу. Спробуй ще раз або онови список збірок.')}</p>}
  </section>
}
