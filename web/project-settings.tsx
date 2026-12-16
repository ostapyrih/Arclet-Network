import {t} from './language'

type Caps={features?:string[];buttons?:string[];axes?:number}
type Sessions={max_players:number;player_create:boolean;relay:boolean;wasm:boolean;save:boolean}
export type Manifest={
  author?:string;license?:string;type?:string;genre?:string;version?:string;min_system?:string;source_url?:string;per_arch_download?:boolean
  server?:string;world?:{max_players:number;player_servers:boolean};sessions?:Sessions
  achievements?:{id:string;title:string;goal?:number}[]
  requires?:Caps;uses?:Caps;display?:string[];net?:{hosts:string[]};ram?:number;ram_wanted?:number
}

export function Capabilities({data:m}:{data:Manifest}){
  const groups=[['requires',m.requires],['uses',m.uses]] as const
  if(!Object.keys(m).length)return null
  return <div className="sdk-summary">
    <h4>{t('Device capabilities','Можливості пристрою')} · game.json</h4>
    <p>{[m.version,m.type,m.author,m.genre,m.license].filter(Boolean).join(' · ')}</p>
    {m.min_system&&<p>{t('Minimum firmware','Мінімальна прошивка')} · {m.min_system}</p>}
    {m.source_url&&<p>{m.source_url}</p>}
    {m.display&&<p>{t('Display','Дисплей')} · {m.display.join(' / ')}</p>}
    {groups.map(([key,caps])=>caps&&<div key={key} className="sdk-caps">
      <b>{key==='requires'?t('Required','Обов’язкові'):t('Optional','Додаткові')}</b>
      {caps.buttons?.map(b=><span key={b}>{b.toUpperCase()}</span>)}
      {caps.features?.map(f=><span key={f}>{f}</span>)}
      {caps.axes!=null&&<span>{t('Axes','Осі')} · {caps.axes}</span>}
    </div>)}
    {m.net?.hosts&&<p>{t('Hosts','Хости')} · {m.net.hosts.join(', ')}</p>}
    {m.ram!=null&&<p>RAM · {m.ram} B</p>}
    {m.ram_wanted!=null&&<p>{t('Target RAM','Бажана RAM')} · {m.ram_wanted} B</p>}
  </div>
}

export function MatchSettings({data:m,busy,change}:{data:Manifest;busy:boolean;change:(policy:Pick<Manifest,'world'|'sessions'>)=>void}){
  const world=m.world
  const session:Sessions=m.sessions||{max_players:4,player_create:true,relay:true,wasm:!!m.server,save:false}
  function edit(changes:Partial<Sessions>){
    change(world?{world:{max_players:changes.max_players??world.max_players,player_servers:changes.player_create??world.player_servers}}:
      {sessions:{...session,...changes}})
  }
  return <div className="svc-policy">
    <h4>{world?t('Persistent world','Постійний світ'):t('Session settings','Налаштування сесій')}</h4>
    {!world&&!m.sessions&&<>
      <p>{t('No Sessions policy yet. Edit a value or add these defaults.','Політики сесій ще немає. Змініть параметр або додайте типові значення.')}</p>
      <button type="button" className="dev-secondary" disabled={busy} onClick={()=>edit({})}>{t('Use defaults','Взяти типові значення')}</button>
    </>}
    <fieldset disabled={busy}>
      <label>{t('Player limit','Ліміт гравців')} <input type="number" min="1" max="32" required name="max_players"
        value={(world?.max_players??session.max_players)||''} onChange={e=>edit({max_players:Number(e.target.value)})}/></label>
      <label><input type="checkbox" name="player_create" checked={world?.player_servers??session.player_create}
        onChange={e=>edit({player_create:e.target.checked})}/>{t('Players can host their own servers','Гравці можуть створювати власні сервери')}</label>
      {!world&&<>
        <label><input type="checkbox" name="relay" checked={session.relay} disabled={!m.server}
          onChange={e=>edit({relay:e.target.checked})}/>UDP Relay</label>
        <label><input type="checkbox" checked={session.wasm} disabled/>WASM · {m.server||t('Add server in the SDK','Задайте server в SDK')}</label>
        <label><input type="checkbox" name="save" checked={session.save} disabled={!session.wasm}
          onChange={e=>edit({save:e.target.checked})}/>{t('Save session state via arc_world','Зберігати стан сесії через arc_world')}</label>
      </>}
    </fieldset>
    {!world&&!m.server&&<small>{t('Relay is required without WASM. Add a server module in game.json to save session state.','Без WASM потрібен Relay. Для збереження стану додайте серверний модуль у game.json.')}</small>}
  </div>
}
