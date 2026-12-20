import {useId,useState} from 'react'
import {ModalFrame} from './modal-frame'
import './install-placement.css'
import {Dropdown} from './dropdown'
import {t} from './language'
import {consoleLabel,size,type Device,type GameStoragePolicy} from './console-data'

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
// The pending website edit is not the console's effective setting yet.
export function resolveTarget(d:Device){
 const current=d.gameStorage?.policy
 return current==='internal'||current==='sd'?current:undefined
}
export function asksInstallTarget(d:Device){
 return d.canPlace===true&&d.gameStorage?.policy==='ask'
}
export function placementChanged(){
 return t('The console storage setting changed. Press Install again.','Налаштування сховища консолі змінилося. Натисни «Встановити» ще раз.')
}
export function targetSupportError(d:Device,target:InstallTarget|undefined){
 if(!d.canPlace&&(target||d.gameStorage))return t('This firmware cannot honor the selected storage. Update the console and try again.',
  'Ця прошивка не може використати вибране сховище. Онови консоль і спробуй знову.')
 if(d.canPlace===true&&!d.gameStorage)return t('The console has not reported its storage setting yet. Open its home screen to sync, then try again.',
  'Консоль ще не повідомила налаштування сховища. Відкрий її головний екран для синхронізації і спробуй ще раз.')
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
 return <section className="storage-setting">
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

export function installPlacementError(device:Device,target:InstallTarget|undefined,bytes?:number){
 const unsupported=targetSupportError(device,target)
 if(unsupported)return unsupported
 const free=target?targetFree(device,target):undefined
 if(free!==undefined&&bytes!==undefined&&free<bytes)return spaceError(bytes-free,target)
}

export function InstallPlacementDialog({device,opener,game,bytes,exact=false,confirmLabel,onConfirm,onDismiss}:{
 device:Device;opener:HTMLElement|null;game:string;bytes?:number;exact?:boolean;confirmLabel:string;
 onConfirm:(target:InstallTarget)=>void;onDismiss:()=>void
}){
 const title=useId(),group=useId()
 const [target,select]=useState<InstallTarget>()
 const policyError=asksInstallTarget(device)?undefined:placementChanged()
 const issue=(volume:InstallTarget)=>installPlacementError(device,volume,exact?bytes:undefined)
 return <ModalFrame open className="install-dialog install-storage-dialog" opener={opener} labelledBy={title} onDismiss={onDismiss}>
  {close=><>
   <h2 id={title}>{t('Where do you want to install?','Куди встановити гру?')}</h2>
   <p>{game} · {consoleLabel(device)}</p>
   {bytes!==undefined&&bytes>0&&<p className="sub">{exact?t('Package size: ','Розмір пакета: '):t('Download size: ','Розмір файлу: ')}{size(bytes)}.</p>}
   {policyError&&<p role="alert">{policyError}</p>}
   <fieldset>
    <legend>{t('Install to','Встановити у')}</legend>
    {(['internal','sd'] as const).map(volume=>{
     const name=volume==='internal'?t('Flash','Флеш-пам’ять'):'SD'
     const error=issue(volume)
     const free=targetFree(device,volume)
     const description=error??(free===undefined?undefined:t(size(free)+' free',size(free)+' вільно'))
     const id=group+'-'+volume
     return <label key={volume} className="install-storage-option">
      <input type="radio" name={group} value={volume} checked={target===volume} disabled={!!(policyError||error)}
       aria-labelledby={id+'-name'} aria-describedby={description?id:undefined} onChange={()=>select(volume)}/>
      <span><strong id={id+'-name'}>{name}</strong>{description&&<small id={id}>{description}</small>}</span>
     </label>
    })}
   </fieldset>
   <div className="install-storage-actions">
    <button type="button" className="b" data-dialog-focus onClick={close}>{t('Cancel','Скасувати')}</button>
    <button type="button" disabled={!target||!!policyError||!!(target&&issue(target))}
     onClick={()=>{if(target&&!policyError&&!issue(target))onConfirm(target)}}>{confirmLabel}</button>
   </div>
  </>}
 </ModalFrame>
}
