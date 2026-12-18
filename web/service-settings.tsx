import {MatchSettings,type Manifest} from './project-settings'
import {useEffect,useState} from 'react'
import {t} from './language'

export const guides={
  matches:[t('Matchmaking','Матчі'),t('Create and discover multiplayer sessions. Configure sessions in game.json as in sdk/examples/session-lab. Poll the request each frame.','Створюйте й шукайте сесії. Заповніть sessions у game.json за прикладом sdk/examples/session-lab. Викликайте poll() кожен кадр.'),
    '#include <arclet/services.h>\narc::Services client;\nclient.find();'],
  runtime:['Runtime',t('Set server in game.json to your server/*.cpp module. Implement ARC_RPC, then publish or register the version in Development. Use a fresh nonce for a new operation and reuse it when retrying that same operation.','Укажіть модуль server/*.cpp у полі server в game.json. Реалізуйте ARC_RPC та опублікуйте версію або зареєструйте її в Development. Для нової операції створюйте новий nonce, а при повторі тієї самої використовуйте попередній.'),
    '#include <arclet/services.h>\narc::Services client;\nclient.rpc("add", nonce, &delta, sizeof delta);'],
  awards:[t('Achievements','Досягнення'),t('Add an achievements array to game.json. Build the game to generate achievements.h. Report progress from the game.','Додайте масив achievements у game.json. Зберіть гру для генерації achievements.h. Передавайте прогрес із гри.'),
    '"achievements": [{"id":"five","title":"Five taps","goal":5}]\n\n#include "achievements.h"\nachievements::a_five.progress(taps);']
}
export type Key=keyof typeof guides
type Draft={genre?:string|null;name:Record<string,string>;description:Record<string,string>;assets:Record<string,string>}
type Config={revision:number;manifest:Manifest;listing:Draft;services:Partial<Record<Key,boolean>>}

export function useSettings(game:string,owner:boolean){
  const [config,set]=useState<Config>()
  const [busy,lock]=useState(false)
  const [error,warn]=useState('')
  useEffect(()=>{
    if(!owner)return
    let disposed=false,reading=false
    const controller=new AbortController()
    async function read(){
      if(reading||disposed)return
      reading=true
      try{
        const r=await fetch('/api/v1/developer/services/'+game,{method:'POST',headers:{'Content-Type':'application/json'},body:'{}',signal:controller.signal})
        if(!r.ok)throw Error()
        const data:Config=await r.json()
        if(!disposed)set(old=>!old||data.revision>=old.revision?data:old)
        if(!disposed)warn('')
      }catch{if(!disposed)warn(t('Settings unavailable. Retrying…','Налаштування недоступні. Повторюємо…'))}
      finally{reading=false}
    }
    void read()
    const timer=setInterval(()=>{if(!document.hidden)void read()},4000)
    return ()=>{disposed=true;clearInterval(timer);controller.abort()}
  },[game,owner])
  async function update(revision:number,services:Config["services"],manifest?:Manifest,listing?:Draft,onFailure?:(status:number)=>void){
    if(!config||busy)return false
    lock(true)
    try{
      const r=await fetch('/api/v1/developer/services/'+game,{method:'POST',headers:{'Content-Type':'application/json'},
        body:JSON.stringify({revision,services,manifest,listing})})
      if(!r.ok){onFailure?.(r.status);throw Error()}
      const next:Config=await r.json()
      set(old=>!old||next.revision>=old.revision?next:old)
      warn('')
      return next
    }catch{if(!onFailure)warn(t('Change not saved. Check the latest settings and retry.','Зміну не збережено. Перевірте актуальні налаштування й повторіть.'));return false}
    finally{lock(false)}
  }
  async function reload(){
    const response=await fetch('/api/v1/developer/services/'+game,{method:'POST',headers:{'Content-Type':'application/json'},body:'{}'})
    if(!response.ok)throw Error(t('Refresh the draft.','Оновіть чернетку.'))
    const next:Config=await response.json()
    set(old=>!old||next.revision>=old.revision?next:old)
  }
  return {config,busy,error,update,reload}
}

// Keep only the edited controls in this tab, never listing contents or an entire manifest.
// Service flags, the SDK manifest and Store listing share one optimistic revision.
type PolicyEdit=Pick<Manifest,'world'|'sessions'>
type Pending={revision:number;flags:Config['services'];policy?:PolicyEdit}
function restore(key:string):Pending|undefined{
  try{
    const p:Pending=JSON.parse(sessionStorage.getItem(key)||'null')
    if(!p||!Number.isSafeInteger(p.revision)||!p.flags||Array.isArray(p.flags)||typeof p.flags!=='object')return
    const flags=Object.entries(p.flags).filter(([k])=>k!=='storage')
    if(!flags.every(([k,v])=>Object.hasOwn(guides,k)&&typeof v==='boolean'))return
    p.flags=Object.fromEntries(flags)
    if(!flags.length&&!p.policy)return
    if(p.policy){
      const world=!!p.policy.world
      const value=p.policy.world||p.policy.sessions
      const fields=world?['player_servers']:['player_create','relay','wasm','save']
      if(!value||Object.keys(p.policy).length!==1||!Number.isFinite(value.max_players)||
        Object.keys(value).length!==fields.length+1||!fields.every(f=>typeof (value as Record<string,unknown>)[f]==='boolean'))return
    }
    return p
  }catch{return}
}

export function useServiceDraft(nick:string,game:string,owner:boolean){
  const sdk=useSettings(game,owner)
  const {config}=sdk
  const key='arclet:services:v1:'+nick+':'+game
  const [pending,set]=useState(()=>restore(key))
  const [failure,fail]=useState<number>()
  const [saved,done]=useState<Key>()
  const [refreshing,refresh]=useState(false)
  const busy=sdk.busy||refreshing
  const stale=!!pending&&(failure===409||failure===-1||pending.revision!==config?.revision)
  const manifest={...config?.manifest,...pending?.policy}
  const flags={...config?.services,...pending?.flags}
  const changed=(Object.keys(guides) as Key[]).filter(k=>pending?.flags[k]!==undefined||k==='matches'&&pending?.policy)
  function remember(next?:Pending){
    set(next)
    try{
      if(next)sessionStorage.setItem(key,JSON.stringify(next))
      else sessionStorage.removeItem(key)
    }catch{/* Private browsing may disable storage. Keep the in-memory draft. */}
  }
  function edit(flag?:Key,policy=pending?.policy){
    if(!owner||!config||busy||stale)return
    done(undefined)
    const changes={...pending?.flags}
    if(flag){
      if(flag in changes)delete changes[flag]
      else changes[flag]=!config.services[flag]
    }
    if(policy){
      const same=(a?:object,b?:object)=>a===b||!!a&&!!b&&Object.entries(a).every(([k,v])=>v===Reflect.get(b,k))
      if(same(policy.world,config.manifest.world)&&same(policy.sessions,config.manifest.sessions))policy=undefined
    }
    const dirty=!!policy||!!Object.keys(changes).length
    remember(dirty?{revision:config.revision,flags:changes,policy}:undefined)
    if(!dirty)fail(undefined)
  }
  async function save(id:Key){
    if(!owner||!config||!pending||busy||stale||!changed.includes(id))return
    const policy=id==='matches'?pending.policy:undefined
    const seats=manifest.sessions?.max_players??manifest.world?.max_players??0
    if(policy&&(!Number.isInteger(seats)||seats<1||seats>32))return
    fail(undefined)
    // Only the active service is saved. After our own success, rebase pending
    // sibling edits onto the revision returned for this atomic write.
    const patch:Config['services']=pending.flags[id]===undefined?{}:{[id]:pending.flags[id]}
    if(policy)patch.matches=!!flags.matches
    let status=0
    const next=await sdk.update(pending.revision,patch,policy?manifest:undefined,undefined,code=>status=code)
    if(next){
      const remaining={...pending.flags}
      delete remaining[id]
      const remainingPolicy=id==='matches'?undefined:pending.policy
      remember(Object.keys(remaining).length||remainingPolicy?{revision:next.revision,flags:remaining,policy:remainingPolicy}:undefined)
      done(id)
    }else fail(status)
  }
  async function cancel(id:Key){
    if(busy||!pending)return
    if(stale){
      // A foreign write may have changed several fields. Do not silently
      // migrate any pending edit to that revision.
      refresh(true)
      try{await sdk.reload()}catch{fail(-1);return}finally{refresh(false)}
      remember()
    }else{
      const flags={...pending.flags}
      delete flags[id]
      const policy=id==='matches'?undefined:pending.policy
      remember(Object.keys(flags).length||policy?{...pending,flags,policy}:undefined)
    }
    fail(undefined);done(undefined)
  }

  return {config,busy,readError:sdk.error,flags,manifest,edit,changed,save,cancel,stale,failure,saved}
}

export function ServiceHeader({game,id,state,owner}:{game:string;id:Key;state:ReturnType<typeof useServiceDraft>;owner:boolean}){
  const {config,busy,stale,readError,flags,manifest,changed,failure,saved}=state
  const [,help,example]=guides[id]
  const dirty=changed.includes(id)
  const enabled=flags[id]
  const network=location.origin==='https://arclet.ostapyrih.com'?'':' --network '+location.origin
  const limit=manifest.sessions?.max_players??manifest.world?.max_players??1
  const badLimit=id==='matches'&&(!Number.isInteger(limit)||limit<1||limit>32)
  return <>
    <form className="match-options svc-draft" onSubmit={e=>{e.preventDefault();void state.save(id)}}>
      <div className="svc-switch"><h3>{t('SDK draft','Чернетка SDK')}</h3>
        {owner&&config&&<button type="button" className="dev-secondary cd-switch svc-build-toggle" disabled={busy||stale} role="switch" aria-checked={!!enabled}
          onClick={()=>state.edit(id)}>{t('In the next build','У наступній збірці')}<span className="cd-switch-track" aria-hidden="true"/></button>}
      </div>
      {owner&&readError&&failure===undefined&&<p role="alert">{readError}</p>}
      {owner&&!config&&!readError&&<p role="status">{t('Loading SDK settings…','Завантаження налаштувань SDK…')}</p>}
      {owner&&config&&<>
        <p>{t('Sync this draft to game.json before building. Published versions stay unchanged.','Синхронізуйте чернетку з game.json перед збіркою. Випущені версії залишаються без змін.')}</p>
        {id==='matches'&&<MatchSettings data={manifest} busy={busy||stale} change={policy=>state.edit(undefined,policy)}/>}
        {id==='runtime'&&<p>{manifest.server?'WASM · '+manifest.server:t('No WASM module. Set server in game.json and implement arc_rpc for RPC calls.','Модуля WASM немає. Вкажіть server у game.json і реалізуйте arc_rpc для викликів RPC.')}</p>}
        {id==='awards'&&manifest.achievements?.map(a=><div className="svc-line" key={a.id}><strong>{a.title}</strong><span>{a.id}</span><b>{t('Goal','Ціль')} · {a.goal??1}</b></div>)}
        {id==='awards'&&!manifest.achievements?.length&&<p>{t('No achievements defined in game.json.','У game.json ще немає досягнень.')}</p>}
        {dirty&&<>
          <p className="svc-dirty">{t('Unsaved','Не збережено')}: {guides[id][0]}</p>
          {badLimit&&<p role="alert">{t('Set the player limit in Matchmaking to 1–32.','Вкажіть у «Матчах» ліміт від 1 до 32 гравців.')}</p>}
          {failure===-1?<p role="alert">{t('Could not reload. Your edits are still here.','Не вдалося оновити. Ваші правки збережено локально.')}</p>:
            stale?<p role="alert">{t('Settings changed elsewhere. Your edits were not saved. Reload to discard them and use the latest revision.','Налаштування змінилися деінде. Правки не збережено. Оновіть, щоб відкинути їх і завантажити останню ревізію.')}</p>:
            failure!==undefined&&<p role="alert">{t('Change not saved. Check the settings and retry.','Зміну не збережено. Перевірте налаштування й повторіть.')}</p>}
          <div className="svc-actions">
            <button type="submit" disabled={busy||stale||badLimit}>{t('Save settings','Зберегти налаштування')}</button>
            <button type="button" className="dev-secondary" disabled={busy} onClick={()=>void state.cancel(id)}>{stale?t('Discard and reload','Відкинути й оновити'):t('Cancel','Скасувати')}</button>
          </div>
        </>}
        {saved===id&&<p role="status">{t('Saved. Sync your project before building.','Збережено. Синхронізуйте проєкт перед збіркою.')}</p>}
      </>}
    </form>
    <details className="dev-help" key={id}><summary>{t('Connect via SDK','Як підключити через SDK')}</summary>
      <p>{t('Sync before building. This also syncs listing text and media in both directions.','Синхронізуйте перед збіркою. Тексти й медіа лістингу також синхронізуються в обидва боки.')}</p>
      <code>{'./arclet login'+network+'\n./arclet services games/'+game+' --watch'+network}</code>
      <p>{t('game.json flag and C++ build constant','Прапорець game.json і константа C++')}</p>
      <code>{'"services": {"'+id+'": true}\n#include "arclet_services.h"\nARCLET_SERVICE_'+id.toUpperCase()}</code>
      <p>{help}</p><small>{t('Example only','Приклад')}</small><code>{example}</code>
    </details>
    {owner&&id==='awards'&&<div className="svc-test">
      <strong>{t('Test a private build','Перевірити приватну збірку')}</strong>
      <p><a href="?view=builds#build-upload">{t('Upload a build','Завантажити збірку')}</a> → <a href="?view=access">{t('Share with test group','Надіслати тестовій групі')}</a></p>
      <small>{t('Sharing does not publish to Production. Register eligible service builds separately in Development under Builds → Test build.','Надсилання не публікує збірку в Production. Сумісні збірки реєструйте окремо в Development: Збірки → Тестувати збірку.')}</small>
    </div>}
  </>
}
