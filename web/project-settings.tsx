import {t} from './language'

type Caps={features?:string[];buttons?:string[];axes?:number}
type Sessions={max_players:number;player_create:boolean;relay:boolean;wasm:boolean;save:boolean}
export type Manifest={
  author?:string;license?:string;type?:string;genre?:string;version?:string;min_system?:string;source_url?:string;per_arch_download?:boolean
  server?:string;sessions?:Sessions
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
