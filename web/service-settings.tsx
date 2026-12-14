import {MatchSettings,type Manifest} from './project-settings'
import {useEffect,useState} from 'react'
import {t} from './language'

export const guides={
  matches:[t('Matchmaking','Матчі'),t('Create and discover multiplayer sessions. Configure sessions in game.json as in sdk/examples/session-lab. Poll the request each frame.','Створюйте й шукайте сесії. Заповніть sessions у game.json за прикладом sdk/examples/session-lab. Викликайте poll() кожен кадр.'),
    '#include <arclet/services.h>\narc::Services client;\nclient.find();'],
  runtime:['Runtime · WASM / RPC',t('Set server in game.json to your server/*.cpp module. Implement ARC_RPC, then publish or register the version in Development. Use a unique nonce for each operation.','Укажіть модуль server/*.cpp у полі server в game.json. Реалізуйте ARC_RPC та опублікуйте версію або зареєструйте її в Development. Для кожної операції потрібен унікальний nonce.'),
    '#include <arclet/services.h>\narc::Services client;\nclient.rpc("add", nonce, &delta, sizeof delta);'],
  storage:[t('Game storage','Сховище гри'),t('Configure Sessions. Store up to 128 bytes per record. Poll until the operation completes and use the returned revision for updates.','Налаштуйте Sessions. Зберігайте до 128 байтів у записі. Дочекайтеся завершення через poll() і передавайте отриману ревізію для оновлень.'),
    '#include <arclet/services.h>\narc::Services client;\nclient.read("inventory", "items");'],
  cloud:['Cloud Save',t('Save locally. The console syncs linked profiles automatically. This build flag does not delete saves or disable system sync.','Зберігайте дані локально. Консоль автоматично синхронізує прив’язані профілі. Прапорець збірки не видаляє сейви й не вимикає системну синхронізацію.'),
    '#include <arclet/arclet.h>\narc::store(0, progress);\narc::load(0, progress);'],
  awards:[t('Achievements','Досягнення'),t('Add an achievements array to game.json. Build the game to generate achievements.h. Report progress from the game.','Додайте масив achievements у game.json. Зберіть гру для генерації achievements.h. Передавайте прогрес із гри.'),
    '"achievements": [{"id":"five","title":"Five taps","goal":5}]\n\n#include "achievements.h"\nachievements::a_five.progress(taps);']
}
export type Key=keyof typeof guides
type Draft={name:Record<string,string>;description:Record<string,string>;assets:Record<string,string>}
type Config={revision:number;manifest:Manifest;listing:Draft;services:Partial<Record<Key,boolean>>}

export function useSettings(game:string,owner:boolean){
  const [config,set]=useState<Config>()
  const [busy,lock]=useState(false)
  const [error,warn]=useState('')
  useEffect(()=>{
    if(!owner)return
    let disposed=false
    const controller=new AbortController()
    async function read(){
      try{
        const r=await fetch('/api/v1/developer/services/'+game,{method:'POST',headers:{'Content-Type':'application/json'},body:'{}',signal:controller.signal})
        if(!r.ok)throw Error()
        const data:Config=await r.json()
        if(!disposed)set(old=>!old||data.revision>=old.revision?data:old)
        if(!disposed)warn('')
      }catch{if(!disposed)warn(t('Settings unavailable. Retrying…','Налаштування недоступні. Повторюємо…'))}
    }
    void read()
    const timer=setInterval(()=>{if(!document.hidden)void read()},4000)
    return ()=>{disposed=true;clearInterval(timer);controller.abort()}
  },[game,owner])
  async function update(revision:number,services:Config["services"],manifest?:Manifest,listing?:Draft){
    if(!config||busy)return false
    lock(true)
    try{
      const r=await fetch('/api/v1/developer/services/'+game,{method:'POST',headers:{'Content-Type':'application/json'},
        body:JSON.stringify({revision,services,manifest,listing})})
      if(!r.ok)throw Error()
      const next:Config=await r.json()
      set(old=>!old||next.revision>=old.revision?next:old)
      warn('')
      return true
    }catch{warn(t('Change not saved. Check the latest settings and retry.','Зміну не збережено. Перевірте актуальні налаштування й повторіть.'));return false}
    finally{lock(false)}
  }
  function toggle(key:Key){
    if(config)return update(config.revision,{[key]:!config.services[key]})
  }
  async function reload(){
    const response=await fetch('/api/v1/developer/services/'+game,{method:'POST',headers:{'Content-Type':'application/json'},body:'{}'})
    if(!response.ok)throw Error(t('Refresh the draft.','Оновіть чернетку.'))
    const next:Config=await response.json()
    set(old=>!old||next.revision>=old.revision?next:old)
  }
  return {config,busy,error,toggle,update,reload}
}

export function ServiceHeader({game,id,state,owner}:{game:string;id:Key;state:ReturnType<typeof useSettings>;owner:boolean}){
  const {config,busy,error,toggle}=state
  const [label,help,example]=guides[id]
  const enabled=config?.services[id]
  const network=location.origin==='https://arclet.ostapyrih.com'?'':' --network '+location.origin
  return <>
    <div className="svc-switch"><h3>{label}</h3>
      {owner&&<button type="button" disabled={!config||busy} role="switch" aria-label={label} aria-checked={!!enabled}
        onClick={()=>void toggle(id)}>{enabled?t('Enabled','Увімкнено'):t('Enable','Увімкнути')}</button>}
    </div>
    {error&&<p role="alert">{error}</p>}
    {owner&&<p>{t('SDK settings for the next build. Published versions stay unchanged.','Налаштування SDK для наступної збірки. Опубліковані версії залишаються без змін.')}</p>}
    {config?.manifest&&id==='matches'&&<MatchSettings data={config.manifest} revision={config.revision} busy={busy}
      save={(manifest,rev)=>state.update(rev,{matches:true},manifest)}/>}
    {config?.manifest?.server&&id==='runtime'&&<p>WASM · {config.manifest.server}</p>}
    {id==='awards'&&config?.manifest?.achievements?.map(a=><div className="svc-line" key={a.id}><strong>{a.title}</strong><span>{a.id}</span><b>{t('Goal','Ціль')} · {a.goal??1}</b></div>)}
    <details className="dev-help" key={id}><summary>{t('Connect via SDK','Як підключити через SDK')}</summary>
      <p>{t('Sign in, then run Studio or watch the source folder.','Увійдіть і запустіть Studio або відстеження папки з кодом.')}</p>
      <code>{'./arclet login'+network+'\n./arclet services games/'+game+' --watch'+network}</code>
      <p>{t('game.json flag and C++ build constant','Прапорець game.json і константа C++')}</p>
      <code>{'"services": {"'+id+'": true}\n#include "arclet_services.h"\nARCLET_SERVICE_'+id.toUpperCase()}</code>
      <p>{help}</p><code>{example}</code>
    </details>
  </>
}
