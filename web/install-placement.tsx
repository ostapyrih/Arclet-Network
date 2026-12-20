import {Dropdown} from './dropdown'
import {t} from './language'
import {size,type Device,type GameStoragePolicy} from './console-data'

export type InstallTarget='internal'|'sd'
export function targetLabel(target:InstallTarget){
 return target==='internal'?t('Internal','Внутрішнє'):'SD'
}
export function legacyTargetLabel(){
 return t('This console chooses the storage location.','Місце встановлення вибирає консоль.')
}
export function requiresTarget(d:Device){
 return d.canPlace===true||!!d.gameStorage
}
export function resolveTarget(d:Device,choice:InstallTarget|''){
 const current=d.gameStorage?.policy
 return choice||(current==='internal'||current==='sd'?current:undefined)
}
export function targetSupportError(d:Device,target:InstallTarget|undefined){
 if(!d.canPlace&&(target||d.gameStorage))return t('This firmware cannot honor the selected storage. Update the console and try again.',
  'Ця прошивка не може використати вибране сховище. Онови консоль і спробуй знову.')
 if(target){
  const reported=freshVolume(d,target)?.state
  if(reported==='unavailable')return t('Selected storage is unavailable.','Вибране сховище недоступне.')
  if(reported==='needs_format')return t('The SD card needs to be formatted.','SD-карту треба відформатувати.')
 }
}
function freshVolume(d:Device,target:InstallTarget){
 const last=d.storageSeen?Date.parse(d.storageSeen):NaN
 const age=Date.now()-last
 if(!d.online||!Number.isFinite(age)||age<0||age>45_000)return
 return d.storage?.[target]
}
export function targetFree(d:Device,target:InstallTarget){
 const volume=freshVolume(d,target)
 if(volume?.state==='mounted'&&typeof volume.free==='number'&&Number.isSafeInteger(volume.free)&&volume.free>=0)return volume.free
}
export function spaceError(additional:number,target?:InstallTarget){
 return target?t('Not enough space on '+targetLabel(target)+'. Free up at least '+size(additional)+'.',
    'Недостатньо місця в «'+targetLabel(target)+'». Звільни щонайменше '+size(additional)+'.'):
    t('Not enough space. Free up at least '+size(additional)+'.','Недостатньо місця. Звільни щонайменше '+size(additional)+'.')
}

function policyLabel(policy:GameStoragePolicy){
 return policy==='ask'?t('Ask each time','Питати щоразу'):targetLabel(policy)
}

export function GameStorageSetting({device,busy,save}:{
 device:Device,busy:boolean,save:(policy:GameStoragePolicy,revision:number)=>void
}){
 const state=device.gameStorage
 return <section className="card">
  <h2>{t('Games storage default','Типове сховище ігор')}</h2>
  {!state?<p className="sub">{t('Waiting for this console to report its setting.','Очікуємо це налаштування від консолі.')}</p>:<>
   <p>{t('Confirmed on console: ','Підтверджено на консолі: ')}<strong>{policyLabel(state.policy)}</strong>.</p>
   {state.pending&&<p role="status">{t('Waiting for the console to apply: ','Очікуємо, поки консоль застосує: ')}<strong>{policyLabel(state.pending.policy)}</strong>.</p>}
   {state.conflict&&<p role="alert">{t('The console changed the setting before the website edit was applied. Choose again to send a new request.',
    'Консоль змінила налаштування до того, як застосувалася зміна із сайту. Вибери ще раз, щоб надіслати новий запит.')}</p>}
   {device.owner&&device.canChangeGameStorage&&<Dropdown label={t('Games storage default','Типове сховище ігор')}
    value={state.policy} disabled={busy||!!state.pending} options={(['internal','sd','ask'] as const).map(value=>({value,label:policyLabel(value)}))}
    onChange={value=>save(value as GameStoragePolicy,state.revision)}/>}
   {device.owner&&!device.canChangeGameStorage&&<p className="sub">{t('A compatible console must sync before the website can change this setting.',
    'Щоб змінити це налаштування на сайті, потрібна синхронізація із сумісною прошивкою.')}</p>}
  </>}
  <p className="sub">{t('Shared with Settings on the console. Choosing storage for one install does not change this default.',
   'Спільне з налаштуваннями консолі. Вибір сховища для окремого встановлення не змінює цей параметр.')}</p>
 </section>
}

export function InstallPlacement({device,target,change,busy,bytes,exact=false}:{
 device:Device,target:InstallTarget|undefined,change:(target:InstallTarget|'')=>void,busy:boolean,bytes?:number,exact?:boolean
}){
 const free=target?targetFree(device,target):undefined
 return <div className="install-placement">
  {device.canPlace?<Dropdown label={t('Install to','Встановити у')} value={target??''} disabled={busy}
   options={[{value:'',label:t('Choose storage','Вибрати сховище')},{value:'internal',label:targetLabel('internal')},{value:'sd',label:targetLabel('sd')}]}
   onChange={value=>change(value as InstallTarget|'')}/>:<p className="sub">{legacyTargetLabel()}</p>}
  {bytes!==undefined&&bytes>0&&<p className="sub">{exact?t('Package size: ','Розмір пакета: '):t('Download size: ','Розмір файлу: ')}{size(bytes)}.
    {free!==undefined&&' '+t(size(free)+' free in the last report.',size(free)+' вільно за останнім звітом.')}</p>}
  {targetSupportError(device,target)&&<p role="alert">{targetSupportError(device,target)}</p>}
 </div>
}
