import {useState} from 'react'
import {t} from './language'
import {formatGameVersion} from './game-version'

export type QueueView={version:number;transport:'relay'|'wasm';seats:number;enabled:boolean;waiting:number;matched_count:number;average_wait_ms:number|null}
type Version={version:number;capacity:number;relay:boolean;wasm:boolean;wasm_registered:boolean}
export function MatchQueue({game,versions,queues,refresh}:{game:string;versions:Version[];queues:QueueView[];refresh:()=>void}){
  const [picked,pick]=useState<number>()
  const eligible=versions.filter(v=>v.capacity>=2&&(v.relay||v.wasm&&v.wasm_registered))
  const v=eligible.find(v=>v.version===picked)||eligible[0]
  const q=queues.find(q=>q.version===v?.version)
  return <section className="svc-section">
    <h3>{t('Automatic matchmaking','Автоматичний підбір')}</h3>
    <p className="svc-muted">{t('Players wait in a queue. When it fills, a private session starts once everyone connects. One region, one queue per build.','Гравці чекають у черзі. Коли склад зібрано, приватна сесія стартує після підключення всіх гравців. Один регіон, одна черга на збірку.')}</p>
    {!v?<p>{t('Register a Sessions build with at least two seats to enable matchmaking.','Зареєструй збірку із Sessions і щонайменше двома місцями, щоб увімкнути підбір.')}</p>:<>
      <label>{t('Build','Збірка')} <select value={v.version} onChange={e=>pick(Number(e.currentTarget.value))}>
        {eligible.map(v=><option key={v.version} value={v.version}>v{formatGameVersion(v.version)}</option>)}
      </select></label>
      <QueueForm key={v.version+':'+JSON.stringify(q&&[q.enabled,q.seats,q.transport])} game={game} v={v} q={q} refresh={refresh}/>
    </>}
    {q&&<div className="svc-inline-summary">
      <span><b>{q.enabled?q.waiting:0}</b> {t('waiting','чекають')}</span>
      <span><b>{q.matched_count}</b> {t('rosters assembled','складів зібрано')}</span>
      {q.average_wait_ms!==null&&<span><b>{(q.average_wait_ms/1000).toFixed(1)} s</b> {t('average wait to assignment','середнє очікування до призначення')}</span>}
    </div>}
  </section>
}

function QueueForm({game,v,q,refresh}:{game:string;v:Version;q?:QueueView;refresh:()=>void}){
  const [seats,seat]=useState(q?.seats??2)
  const [transport,mode]=useState(q?.transport??(v.wasm&&v.wasm_registered?'wasm':'relay'))
  const [enabled,enable]=useState(q?.enabled??false)
  const [busy,saving]=useState(false)
  const [error,warn]=useState(false)
  const [saved,done]=useState(false)
  return <form className="svc-policy" onSubmit={async e=>{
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
    <fieldset disabled={busy}>
      <label><input type="checkbox" checked={enabled} onChange={e=>{enable(e.currentTarget.checked);done(false)}} /> {t('Accept new searches','Приймати нові запити на підбір')}</label>
      <label>{t('Players per match','Гравців у матчі')} <input type="number" min="2" max={v.capacity} required value={seats||''} onChange={e=>{seat(Number(e.currentTarget.value));done(false)}}/></label>
      <label>{t('Transport','Транспорт')} <select value={transport} onChange={e=>{mode(e.currentTarget.value as QueueView['transport']);done(false)}}>
        {v.wasm&&v.wasm_registered&&<option value="wasm">WASM</option>}
        {v.relay&&<option value="relay">UDP Relay</option>}
      </select></label>
      <button type="submit" className="dev-secondary" disabled={saved||(!q&&!enabled)}>{saved?t('Saved','Збережено'):t('Save queue','Зберегти чергу')}</button>
      {error&&<span role="alert">{t('Could not save this queue. Check the build policy.','Не вдалося зберегти чергу. Перевір політику збірки.')}</span>}
    </fieldset>
  </form>
}
