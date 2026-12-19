import {t} from './language'

type Capabilities={buttons:string[];features:string[];axes:number}
export type BuildCompatibility={
 sdk_version:string;min_system:string;min_system_floor:string
 // Pre-ABI 1.0 builds have expanded capability fields. ABI 1.0 stores
 // its signed manifest instead and exposes permissions as a separate list.
 display?:string[];requires?:Capabilities;uses?:Capabilities
 manifest?:string;permissions?:string[]
}
const labels:Record<string,string>={
 mono:t('Monochrome','Монохромний'),color:t('Color','Кольоровий'),audio:t('Audio','Звук'),
 net:t('Network access','Доступ до мережі'),sd:t('SD card','Карта SD'),rumble:t('Vibration','Вібрація'),
 local:t('Nearby multiplayer','Локальна мережева гра'),match:t('Online matchmaking','Пошук онлайн-матчів'),
 'cloud-database':t('Cloud Database','Хмарна база даних'),'cloud-files':t('Cloud Files','Хмарні файли'),
 server:t('Server logic','Серверна логіка'),sessions:t('Multiplayer sessions','Мережеві сесії')
}
const words=(items?:string[])=>Array.isArray(items)?items.filter(x=>typeof x==='string').map(x=>labels[x]??x.toUpperCase()).join(', '):''
function capabilities(c:Capabilities){
 const buttons=words(c.buttons)
 return [words(c.features),buttons?t('Buttons: ','Кнопки: ')+buttons:'',
  c.axes?t(`${c.axes} analog axes`,`Аналогові осі: ${c.axes}`):''].filter(Boolean).join(' · ')||t('None','Немає')
}
export const systemVersionLabel=(value:string)=>t(`Arclet OS ${value} or newer`,`Arclet OS ${value} або новіша`)

export function capabilityFacts(c:BuildCompatibility):[string,string][]{
 const facts:[string,string][]=[[t('SDK version','Версія SDK'),c.sdk_version]]
 const panels=words(c.display)
 if(panels)facts.push([t('Display','Екран'),panels])
 if(c.requires)facts.push([t('Required capabilities','Обов’язкові можливості'),capabilities(c.requires)])
 if(c.uses)facts.push([t('Optional capabilities','Додаткові можливості'),
  capabilities({...c.uses,axes:c.uses.axes>(c.requires?.axes??0)?c.uses.axes:0})])
 if(Array.isArray(c.permissions))facts.push([t('Declared permissions','Заявлені дозволи'),words(c.permissions)||t('None','Немає')])
 return facts
}
export function BuildCompatibilityFacts({data}:{data?:BuildCompatibility|null}){
 if(!data)return <p className="release-info">{t('This earlier build did not record SDK compatibility details.',
  'Для цієї попередньої збірки дані сумісності SDK не збережено.')}</p>
 return <dl className="build-compatibility">{[[t('System version','Версія системи'),systemVersionLabel(data.min_system)],...capabilityFacts(data)].map(([label,value])=>
  <div key={label}><dt>{label}</dt><dd>{value}</dd></div>)}</dl>
}
