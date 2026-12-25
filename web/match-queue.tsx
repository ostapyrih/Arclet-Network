import {apiFetch} from './api'
import {useServiceSignal,isBuildDigest,realmLabel,type ServiceRealm} from './service-environment'
import {Dropdown} from './dropdown'
import {useEffect,useState} from 'react'
import {t,language} from './language'
import {MatchmakingAnalytics,Metric,wait,type AnalyticsWindow} from './matchmaking-analytics'
import './matchmaking-analytics.css'
import {formatGameVersion} from './game-version'

export type QueueView={version:number;build_sha512:string;enabled:boolean;waiting:number;matched_count:number;average_wait_ms:number|null}
type Version={version:number;build_sha512:string;queue_eligible:boolean}

export function MatchQueue({game,realm,versions,queues,refresh,owner,analyticsRevision}:{owner:boolean;game:string;realm:ServiceRealm;versions:Version[];queues:QueueView[];refresh:()=>void;analyticsRevision:number}){
  const [window,choose]=useState<AnalyticsWindow>('24h')
  const [picked,pick]=useState<string>()
  const eligible=versions.filter(v=>isBuildDigest(v.build_sha512)&&(v.queue_eligible||
    queues.some(q=>q.build_sha512===v.build_sha512&&q.version===v.version)))
  const v=eligible.find(v=>v.build_sha512===picked)||eligible[0]
  const q=queues.find(q=>q.build_sha512===v?.build_sha512&&q.version===v?.version)
  const buildLabel=(v:Version)=>{
    const lane=realm==='production'?'Store':realmLabel(realm)
    return formatGameVersion(v.version)+' · '+lane+
      (eligible.some(other=>other.version===v.version&&other.build_sha512!==v.build_sha512)?' · '+v.build_sha512.slice(0,12):'')
  }
  return <div className="svc-match-queue">
    {!v?<section className="svc-section svc-empty"><h3>{t('No eligible builds','Немає сумісних збірок')}</h3>
      <p>{t('Register a signed Sessions build with at least two seats and Relay or a registered WASM module.','Зареєструй підписану збірку Sessions принаймні на двох гравців із Relay або зареєстрованим WASM-модулем.')}</p>
      {owner&&<a href="?view=builds#service-test-builds">{t('Open builds','Відкрити збірки')}</a>}</section>:<>
      <div className="svc-queue-card">
        <div className="svc-match-controls svc-toolbar">
          <div className="svc-queue-build">{t('Build','Збірка')} {eligible.length>1?
            <Dropdown label={t('Build','Збірка')} value={v.build_sha512} onChange={pick}
              options={eligible.map(v=>({value:v.build_sha512,label:buildLabel(v)}))}/>:
            <span className="svc-build-pill">{buildLabel(v)}</span>}</div>
          <QueueControl key={v.build_sha512} game={game} realm={realm} version={v.version} digest={v.build_sha512} q={q} refresh={refresh} owner={owner}/>
        </div>
        <h3>{t('Queue statistics','Статистика черги')}</h3>
        <dl className="svc-match-current">
          <Metric label={t('Waiting now','Зараз у черзі')} value={q?q.waiting.toLocaleString(language):'—'}
            note={t('At last refresh','На момент оновлення')} featured/>
          <Metric label={t('Rosters assembled','Складів зібрано')} value={q?q.matched_count.toLocaleString(language):'—'}
            note={t('All time for this build','Усього для цієї збірки')}/>
          <Metric label={t('Average wait','Середнє очікування')} value={wait(q?.average_wait_ms)}
            note={t('From joining the queue to a match','Від входу в чергу до підбору')}/>
        </dl>
        {!q&&<p className="svc-match-notice">{t('No queue configured for this build yet.','Для цієї збірки чергу ще не налаштовано.')}</p>}
      </div>
      <MatchmakingAnalytics game={game} realm={realm} version={v.version} digest={v.build_sha512} window={window} choose={choose} revision={analyticsRevision}/>
    </>}
  </div>
}

function QueueControl({game,realm,version,digest,q,refresh,owner}:{owner:boolean;game:string;realm:ServiceRealm;version:number;digest:string;q?:QueueView;refresh:()=>void}){
  // Keep the new value visible until a fresh usage snapshot confirms it.
  const requestSignal=useServiceSignal()
  const [pending,setPending]=useState<boolean>()
  const [busy,saving]=useState(false)
  const [error,warn]=useState(false)
  useEffect(()=>{
    if(q&&q.enabled===pending)setPending(undefined)
  },[q,pending])
  async function toggle(enabled:boolean){
    const signal=requestSignal()
    const previous=pending
    saving(true);setPending(enabled);warn(false)
    try{
      const response=await apiFetch('/api/v1/developer/matchmaking/'+encodeURIComponent(game),{
        method:'POST',headers:{'Content-Type':'application/json'},
        body:JSON.stringify({version,buildSHA512:digest,enabled,environment:realm}),signal
      })
      if(!response.ok)throw Error()
      if(!signal.aborted)refresh()
    }catch{if(!signal.aborted){setPending(previous);warn(true)}}
    finally{if(!signal.aborted)saving(false)}
  }
  const enabled=pending??q?.enabled??false
  return <div className="svc-match-switch" aria-busy={busy}>
      {owner?<label className="svc-accept">{t('Accept new searches','Приймати гравців')} <input role="switch" type="checkbox" checked={enabled} disabled={busy} onChange={e=>void toggle(e.currentTarget.checked)}/></label>:
        <span>{enabled?t('Accepting searches','Пошук увімкнено'):t('Queue disabled','Чергу вимкнено')}</span>}
    {error&&<p role="alert">{t('Could not update the queue. Try again or refresh the build list.','Не вдалося перемкнути чергу. Спробуй ще раз або онови список збірок.')}</p>}
  </div>
}
