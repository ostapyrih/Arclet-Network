import {t} from './language'

type Capabilities={buttons:string[];features:string[];axes:number}
export type BuildCompatibility={
 sdk_version:string;min_system:string;min_system_floor:string;display:string[]
 requires:Capabilities;uses:Capabilities
}
const labels:Record<string,string>={
 mono:t('Monochrome','Монохромний'),color:t('Color','Кольоровий'),audio:t('Audio','Звук'),
 net:t('Network access','Доступ до мережі'),sd:t('SD card','Карта SD'),rumble:t('Vibration','Вібрація'),
 local:t('Nearby multiplayer','Локальна мережева гра'),match:t('Online matchmaking','Пошук онлайн-матчів'),
 server:t('Server logic','Серверна логіка'),world:t('Persistent worlds','Постійні світи'),sessions:t('Multiplayer sessions','Мережеві сесії')
}
const words=(items:string[])=>items.map(x=>labels[x]??x.toUpperCase()).join(', ')
function capabilities(c:Capabilities){
 return [words(c.features),c.buttons.length?t('Buttons: ','Кнопки: ')+words(c.buttons):'',
  c.axes?t(`${c.axes} analog axes`,`Аналогові осі: ${c.axes}`):''].filter(Boolean).join(' · ')||t('None','Немає')
}
export const systemVersionLabel=(value:string)=>t(`Arclet OS ${value} or newer`,`Arclet OS ${value} або новіша`)

export function capabilityFacts(c:BuildCompatibility):[string,string][]{
 return [
  [t('SDK version','Версія SDK'),c.sdk_version],
  [t('Display','Екран'),words(c.display)],
  [t('Required capabilities','Обов’язкові можливості'),capabilities(c.requires)],
  [t('Optional capabilities','Додаткові можливості'),capabilities({...c.uses,axes:c.uses.axes>c.requires.axes?c.uses.axes:0})]
 ]
}
export function BuildCompatibilityFacts({data}:{data?:BuildCompatibility|null}){
 if(!data)return <p className="release-info">{t('This earlier build did not record SDK compatibility details.',
  'Для цієї попередньої збірки дані сумісності SDK не збережено.')}</p>
 return <dl className="build-compatibility">{[[t('System version','Версія системи'),systemVersionLabel(data.min_system)],...capabilityFacts(data)].map(([label,value])=>
  <div key={label}><dt>{label}</dt><dd>{value}</dd></div>)}</dl>
}
