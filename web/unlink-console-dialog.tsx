import {useEffect,useId,useState} from 'react'
import {ModalFrame} from './modal-frame'
import {consoleApi} from './console-api'
import {consoleLabel,type Device} from './console-data'
import {Dropdown} from './dropdown'
import {t} from './language'

export function UnlinkConsoleDialog({device,nick,opener,dismiss,onUnlinked}:{device:Device,nick:string,opener:HTMLElement,dismiss:()=>void,onUnlinked:(number:number)=>void}){
 const title=useId()
 const [players,setPlayers]=useState<string[]>()
 const [next,setNext]=useState('')
 const [error,setError]=useState('')
 const [saving,setSaving]=useState(false)
 const number=device.number
 useEffect(()=>{
  let current=true
  consoleApi('console-unlink',{console:number,action:'inspect'}).then(data=>{
   if(current)setPlayers((data.items??[]).map((player:{nick:string})=>player.nick))
  }).catch((e:Error)=>{if(current)setError(e.message)})
  return ()=>{current=false}
 },[number])
 async function confirm(){
  if(saving||!players||error||(players.length&&!next))return
  setSaving(true)
  try{
   await consoleApi('console-unlink',{console:number,action:'confirm',...(next?{nick:next}:{})})
   onUnlinked(number)
  }catch(e){setError(e instanceof Error?e.message:t('Connection unavailable','Немає з’єднання'));setSaving(false)}
 }
 return <ModalFrame open className="install-dialog unlink-console" opener={opener} labelledBy={title} blockDismiss={saving} onDismiss={dismiss}>
  {close=><>
   <h2 id={title}>{t('Unlink console','Відв’язати консоль')}?</h2>
   <p><strong>@{nick}</strong>{t(' will be signed out on ',' вийде з акаунта на консолі ')}<strong>{consoleLabel(device)} · #{number}</strong>{t(' the next time it syncs. You must sign in again to relink it.',' під час наступної синхронізації. Для повторної прив’язки потрібно ввійти знову.')}</p>
   <p>{t('Other player profiles, installed games, local saves and cloud saves are kept. Console management requests are cleared.','Профілі інших гравців, встановлені ігри, локальні й хмарні збереження залишаться. Чергу керування цією консоллю буде очищено.')}</p>
   {!players&&!error&&<p role="status">{t('Checking linked players…','Перевіряємо прив’язаних гравців…')}</p>}
   {!!players?.length&&<><p>{next?t('Console ownership will transfer to @'+next+'.','Власником консолі стане @'+next+'.'):t('Choose which linked player will become the console owner.','Оберіть, хто з прив’язаних гравців стане власником консолі.')}</p><Dropdown label={t('New owner','Новий власник')} value={next} disabled={saving} onChange={setNext} options={[
    {value:'',label:t('Choose a linked player','Оберіть прив’язаного гравця')},...players.map(nick=>({value:nick,label:nick}))]}/></>}
   {error&&<p role="alert">{error}</p>}
   <div className="actions">
    <button className="b" data-dialog-focus disabled={saving} onClick={close}>{t('Cancel','Скасувати')}</button>
    <button className="b danger" disabled={saving||!!error||!players||!!(players.length&&!next)} onClick={confirm}>{t('Unlink console','Відв’язати консоль')}</button>
   </div>
  </>}
 </ModalFrame>
}
