import {BuildCompatibilityFacts,type BuildCompatibility} from './build-compatibility'
import {t} from './language'

type Target = {
 architecture:string;layout:string;code_bytes:number;data_bytes:number;bss_bytes:number;resource_bytes:number
}
export type PackageInspection = {
 schema:number;format:string;format_version:number;native_abi:string;package_api_mode:string
 targets:Target[];declared_network_hosts:string[]
 wasm?:{version:number;bytes:number;rpc_export:boolean;world_export:boolean}
 sessions_policy?:{max_players:number;player_create:boolean;relay:boolean;wasm:boolean;save:boolean}
}

const layouts:Record<string,string>={
 ram:t('RAM load','Завантаження в RAM'),
 flash_mappable:t('Flash mapping (XIP)','Виконання з флешпам’яті (XIP)'),
 streamed_resources:t('Streamed resources','Потокове читання ресурсів'),
}
const architectures:Record<string,string>={esp32:'ESP32',esp32s3:'ESP32-S3',riscv32:'RISC-V 32'}
const displayBytes=(size:number)=>t(`${size.toLocaleString()} B`,`${size.toLocaleString()} Б`)

export function BuildDetailsFacts({compatibility,inspection}:{compatibility?:BuildCompatibility|null;inspection?:PackageInspection|null}){
 const report=inspection?.schema===1&&inspection.targets?.length?inspection:undefined
 const rows:[string,string][]=report?[
  [t('Package format','Формат пакета'),`${report.format} · v${report.format_version}`],
  [t('Native ABI','Нативний ABI'),report.native_abi],
  [t('Packaged API mode','Режим API в пакеті'),report.package_api_mode==='arduboy'?'Arduboy':t('Native','Нативний')],
  ...report.targets.map(({architecture,layout,resource_bytes}):[string,string]=>[
   architectures[architecture]??architecture,
   [layouts[layout]??t('Unknown resource mode','Невідомий режим ресурсів'),
    resource_bytes>0?t(`${displayBytes(resource_bytes)} of resources`,`ресурси: ${displayBytes(resource_bytes)}`):''].filter(Boolean).join(' · ')
  ]),
 ]:[]
 if(report?.wasm) {
  const wasm=report.wasm
  rows.push([t('WASM interface','Інтерфейс WASM'),[
   `WASM v${wasm.version}`,
   wasm.rpc_export?t('RPC export','Експорт RPC'):'',
   wasm.world_export?t('Legacy checkpoint export (inactive)','Старий експорт збережень (неактивний)'):'',
  ].filter(Boolean).join(' · ')])
 }
 if(report?.sessions_policy) {
  const p=report.sessions_policy
  rows.push([t('Sessions policy','Політика сесій'),[
   t(`Max players: ${p.max_players}`,`Гравців: до ${p.max_players}`),
   [p.relay?'Relay':'',p.wasm?'WASM':''].filter(Boolean).join(' + '),
   p.save?t('Legacy checkpoints retired','Старі збереження сесій вимкнено'):'',
  ].filter(Boolean).join(' · ')])
 }
 return <div className="build-inspection">
  {report?<section className="build-inspection-verified">
   <h4>{t('Checked package structure','Перевірено в пакеті')}</h4>
   <dl className="build-compatibility">{rows.map(([label,value])=>
    <div key={label}><dt>{label}</dt><dd>{value}</dd></div>)}</dl>
   <p className="release-info">{t('Checked from the uploaded file without running the game.',
    'Перевірено за вмістом файлу без запуску гри.')}</p>
  </section>:<p className="release-info">{t('No server inspection report was recorded for this build.',
   'Для цієї збірки немає звіту серверної перевірки пакета.')}</p>}
  <section className="build-inspection-declared">
   <h4>{t('Declared compatibility','Заявлена сумісність')}</h4>
   <BuildCompatibilityFacts data={compatibility}/>
   {!!report?.declared_network_hosts?.length&&<dl className="build-compatibility">
    <div><dt>{t('Declared network hosts','Заявлені мережеві хости')}</dt><dd>{report.declared_network_hosts.join(', ')}</dd></div>
   </dl>}
   {report&&<p className="release-info">{t('Hardware needs and network hosts come from the package manifest. This report does not verify how the game uses them or grant network access.',
    'Вимоги до пристрою й мережеві хости взято з маніфесту. Звіт не підтверджує, як гра їх використовує, і не надає доступу до мережі.')}</p>}
  </section>
 </div>
}
