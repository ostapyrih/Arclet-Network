import {useEffect,useState} from 'react'
import {t,language} from './language'
import {formatGameVersion} from './game-version'

export type QueueView={version:number;transport:'relay'|'wasm';seats:number;enabled:boolean;waiting:number;matched_count:number;average_wait_ms:number|null}
type Version={version:number;capacity:number;relay:boolean;wasm:boolean;wasm_registered:boolean;published?:boolean;stage?:string}
export function MatchQueue({game,versions,queues,refresh,owner}:{owner:boolean;game:string;versions:Version[];queues:QueueView[];refresh:()=>void}){
  const [picked,pick]=useState<number>()
  const eligible=versions.filter(v=>v.capacity>=2&&(v.relay||v.wasm&&v.wasm_registered))
  const v=eligible.find(v=>v.version===picked)||eligible[0]
  const q=queues.find(q=>q.version===v?.version)
  return <div className="svc-match-queue">
    {!v?<section className="svc-section svc-empty"><h3>{t('No eligible builds','Немає сумісних збірок')}</h3>
      <p>{t('Register a signed Sessions build with at least two seats and Relay or a registered WASM module.','Зареєструй підписану збірку Sessions принаймні на двох гравців із Relay або зареєстрованим WASM-модулем.')}</p>
      {owner&&<a href="?view=builds#service-test-builds">{t('Open builds','Відкрити збірки')}</a>}</section>:<>
      <label className="svc-queue-build">{t('Build','Збірка')} <select value={v.version} onChange={e=>pick(Number(e.currentTarget.value))}>
        {eligible.map(v=><option key={v.version} value={v.version}>v{formatGameVersion(v.version)}{v.published?' · Store':v.stage==='development'?' · Development':''}</option>)}
      </select></label>
      <QueueForm key={v.version} game={game} v={v} q={q} refresh={refresh} owner={owner}/>
    </>}
  </div>
}

function QueueForm({game,v,q,refresh,owner}:{owner:boolean;game:string;v:Version;q?:QueueView;refresh:()=>void}){
  const [edits,setEdits]=useState<Partial<Pick<QueueView,'seats'|'enabled'|'transport'>>>({})
  const seats=edits.seats??q?.seats??2
  const transport=edits.transport??q?.transport??(v.wasm&&v.wasm_registered?'wasm':'relay')
  const enabled=edits.enabled??q?.enabled??false
  const [busy,saving]=useState(false)
  const [error,warn]=useState(false)
  const [saved,done]=useState(false)
  useEffect(()=>{
    if(saved&&q&&q.seats===seats&&q.transport===transport&&q.enabled===enabled&&Object.keys(edits).length)setEdits({})
  },[saved,q,seats,transport,enabled,edits])
  const dirty=enabled!==(q?.enabled??false)||seats!==(q?.seats??2)||transport!==(q?.transport??(v.wasm&&v.wasm_registered?'wasm':'relay'))
  return <section className="svc-section"><form className="svc-policy svc-queue-form" onSubmit={async e=>{
    e.preventDefault();saving(true);warn(false);done(false)
    try{
      const response=await fetch('/api/v1/developer/matchmaking/'+encodeURIComponent(game),{
        method:'POST',headers:{'Content-Type':'application/json'},
        body:JSON.stringify({version:v.version,enabled,seats,transport})
      })
      if(!response.ok)throw Error()
      done(true);refresh()
    }catch{warn(true)}finally{saving(false)}
  }}>
    <div className="svc-toolbar"><h3>{t('Automatic matchmaking','Автоматичний підбір')}</h3>
      {owner?<label className="svc-accept">{t('Accept new searches','Приймати нові запити на підбір')} <input role="switch" type="checkbox" checked={enabled} disabled={busy} onChange={e=>{setEdits({...edits,enabled:e.currentTarget.checked});done(false)}}/></label>:
        <span>{enabled?t('Accepting searches','Пошук увімкнено'):t('Queue disabled','Чергу вимкнено')}</span>}
    </div>
    {q?<div className="svc-inline-summary svc-queue-stats">
      <span><b>{q.waiting}</b> {t('waiting','чекають')}</span>
      <span><b>{q.matched_count}</b> {t('rosters assembled','складів зібрано')}</span>
      <span><b>{q.average_wait_ms==null?'—':(q.average_wait_ms/1000).toLocaleString(language,{maximumFractionDigits:1})+' '+t('s','с')}</b> {t('average wait to assignment','середнє очікування до призначення')}</span>
    </div>:<p className="svc-muted">{t('No queue configured for this build yet.','Для цієї збірки чергу ще не налаштовано.')}</p>}
    {owner&&<fieldset disabled={busy}>
      <label>{t('Players per match','Гравців у матчі')} <input type="number" min="2" max={v.capacity} required value={seats||''} onChange={e=>{setEdits({...edits,seats:Number(e.currentTarget.value)});done(false)}}/></label>
      <button type="submit" className="svc-queue-save" data-saved={saved||undefined} disabled={saved||!dirty||(!q&&!enabled)}>{saved?t('Saved','Збережено'):t('Save queue','Зберегти чергу')}</button>
      <details className="svc-queue-more"><summary>{t('More','Додатково')}</summary><label>{t('Transport','Транспорт')} <select value={transport} onChange={e=>{setEdits({...edits,transport:e.currentTarget.value as QueueView['transport']});done(false)}}>
        {v.wasm&&v.wasm_registered&&<option value="wasm">WASM</option>}
        {v.relay&&<option value="relay">UDP Relay</option>}
      </select></label></details>

      {error&&<span role="alert">{t('Could not save this queue. Check the build policy.','Не вдалося зберегти чергу. Перевір політику збірки.')}</span>}
    </fieldset>}
  </form></section>
}
