import {useEffect,useRef,useState} from 'react'
import {AsyncState} from './async-state'
import {Dropdown} from './dropdown'
import {ReleaseChip,type Build} from './developer-releases'
import {formatGameVersion} from './game-version'
import {language,t} from './language'
import {ModalFrame} from './modal-frame'
import {invitePath,testGroupAction,validTestInvite,type CreatedInvite,type TestGroupState} from './test-group-api'
import './test-group.css'

type Dialog={kind:'share'}|{kind:'member';nick:string}|{kind:'revoke';id:number}|{kind:'link';token:string}
const send=t('Send to group','Надіслати в групу')
const revoke=t('Revoke','Відкликати')
const buildLabel=t('Build','Збірка')
const shareLabel=t('Send a build to the test group','Надіслати збірку в тестову групу')
const nickPattern=/^[a-zA-Z0-9_]{3,20}$/
const version=(b:Build)=>'v'+formatGameVersion(b.version)
const errorText=(e:unknown)=>e instanceof Error?e.message:t('Request failed.','Запит не вдався.')

export function TestGroup({game,group,members,builds,refresh}:{game:string;group?:TestGroupState;members:string[];builds:Build[];refresh:()=>void}){
 const [nick,setNick]=useState('')
 const [dialog,setDialog]=useState<Dialog>()
 const [selected,setSelected]=useState('')
 const [pending,setPending]=useState(false)
 const [notice,setNotice]=useState('')
 const [error,setError]=useState('')
 const [copied,setCopied]=useState(false)
 // A link is recoverable only while this tab's component holds its newly issued token.
 const [issued,setIssued]=useState<ReadonlyMap<number,string>>(()=>new Map())
 const opener=useRef<HTMLElement|null>(null)
 const urlField=useRef<HTMLInputElement>(null)
 const full=!!group&&group.used>=group.limit
 const shared=builds.filter(b=>b.test_shared&&!b.published)
 const eligible=builds.filter(b=>!b.published&&!b.test_shared)
 const selectedBuild=eligible.find(b=>b.sha512===selected)
 const actionArgs=useRef(false)
 const onRefresh=useRef(refresh)
 onRefresh.current=refresh
 useEffect(()=>{
  const next=group?.invites.reduce((at,i)=>Math.min(at,Date.parse(i.expires_at)),Infinity)
  if(next===undefined||!Number.isFinite(next))return
  const timer=setTimeout(()=>onRefresh.current(),Math.max(1_000,next-Date.now()+1_000))
  return ()=>clearTimeout(timer)
 },[group])
 function open(next:Dialog,trigger:HTMLElement){
  opener.current=trigger
  setDialog(next)
  setError('')
  setCopied(false)
 }
 async function mutate<T>(action:string,fields:Record<string,string|number>,done:(r:T|undefined)=>void){
  if(actionArgs.current)return
  actionArgs.current=true
  setPending(true);setError('');setNotice('')
  try{
   const response=await testGroupAction<T>(action,{game,...fields})
   done(response)
   refresh()
  }catch(e){setError(errorText(e))}
  finally{setPending(false);actionArgs.current=false}
 }
 function create(trigger:HTMLElement){
  void mutate<CreatedInvite>('createInvite',{},invite=>{
   if(!invite?.id||!validTestInvite(invite.token))throw Error(t('Could not read the new invitation. Refresh the group and revoke it before creating another.','Не вдалося отримати нове запрошення. Оновіть групу й відкличте його перед створенням нового.'))
   setIssued(items=>new Map(items).set(invite.id,invite.token))
   open({kind:'link',token:invite.token},trigger)
  })
 }
 function confirm(){
  if(!dialog)return
  if(dialog.kind==='share'&&selectedBuild){
   void mutate('publishTestBuild',{code:selectedBuild.sha512},()=>{
    setDialog(undefined);setNotice(t('Build shared with the test group.','Збірку надіслано в тестову групу.'))
   })
  }else if(dialog.kind==='member'){
   void mutate('uninvite',{text:dialog.nick},()=>{
    setDialog(undefined);setNotice(t('Tester access revoked.','Доступ тестувальника відкликано.'))
   })
  }else if(dialog.kind==='revoke'){
   const id=dialog.id
   void mutate('revokeInvite',{job:id},()=>{
    setIssued(items=>{const next=new Map(items);next.delete(id);return next})
    setDialog(undefined);setNotice(t('Invitation link revoked.','Посилання відкликано.'))
   })
  }
 }
 const h=t('Test group','Тестова група')
 const dialogTitle=dialog?.kind==='share'?shareLabel:dialog?.kind==='member'?t('Revoke tester access?','Відкликати доступ?'):
  dialog?.kind==='revoke'?t('Revoke invitation link?','Відкликати посилання?'):t('Invitation link','Посилання на запрошення')
 const dialogCopy=dialog?.kind==='share'?
  t('Members can download this build once you share it. It will not be published in the Store.','Учасники групи зможуть завантажити цю збірку після надсилання. У магазині вона не з’явиться.'):
  dialog?.kind==='member'?t(`@${dialog.nick} will no longer be able to download group builds.`,`@${dialog.nick} більше не зможе завантажувати збірки групи.`):
  dialog?.kind==='revoke'?t('Nobody can join using this link after you revoke it.','Після відкликання за цим посиланням уже не можна буде приєднатися.'):
  t('Share this link privately. One Arclet ID can use it within 7 days.','Поділіться посиланням приватно. Один Arclet ID може використати його протягом 7 днів.')
 const url=dialog?.kind==='link'?location.origin+invitePath+'#'+dialog.token:''
 const actionClass='release-action'
 return <section className="dev-panel test-group" aria-labelledby="test-group-title">
  <header>
   <h2 id="test-group-title">{h}</h2>
   <p>{t('Manage members and choose which builds they get.','Керуйте учасниками й вирішуйте, які збірки вони отримають.')}</p>
  </header>
  {!group?<AsyncState kind="error" retry={{label:t('Refresh','Оновити'),className:actionClass,onClick:refresh}}>
   {t('Test group information is unavailable.','Дані тестової групи недоступні.')}
  </AsyncState>:<div className="test-group-board">
   <div className="release-card test-group-build">
    <div className="test-group-heading">
     <div><h3>{t('Test builds','Збірки для тестування')}</h3>
      {shared[0]?<div className="test-group-shared">
       <strong>{version(shared[0])}</strong>
       <ReleaseChip state={{tone:'live',text:t('Available to the group','Доступна групі')}}/>
      </div>:<p>{t('No private build shared yet.','Ще жодну приватну збірку не надіслано.')}</p>}
     </div>
     <button type="button" className={actionClass+' primary'} disabled={pending||!eligible.length} onClick={e=>{
      setSelected(eligible[0].sha512);open({kind:'share'},e.currentTarget)
     }}>{send}</button>
    </div>
    <p>{t('Uploaded builds are hidden from testers until you share them. Sharing does not publish to the Store.','Завантажені збірки приховані від тестувальників, доки ви не надішлете їх групі. У магазині вони не з’являться.')}</p>
    {!eligible.length&&<p>{t('Upload a build from Builds to share a new version.','Завантажте нову версію у вкладці «Збірки», щоб надіслати її групі.')}</p>}
    {shared.length>1&&<p>{t('Other shared private builds: ','Інші надіслані приватні збірки: ')}{shared.slice(1).map(version).join(', ')}</p>}
   </div>
   <div className="release-card test-group-invitations">
    <div className="test-group-heading">
     <h3>{t('Invite a tester','Запросити тестувальника')}</h3>
     <span className="test-group-seats" role="status"><strong>{group.used} {t('of','із')} {group.limit}</strong> {t('seats used','місць зайнято')}</span>
    </div>
    <div className="test-group-options">
     <form onSubmit={e=>{
      e.preventDefault()
      const name=nick.trim().replace(/^@/,'')
      if(pending||full||!nickPattern.test(name))return
      if(members.some(m=>m.toLowerCase()===name.toLowerCase())){
       setError(t('This tester already has access.','Цей тестувальник уже має доступ.'));return
      }
      void mutate('invite',{text:name},()=>{setNick('');setNotice(t('Tester added.','Тестувальника додано.'))})
     }}>
      <label htmlFor="test-group-nick">{t('By Arclet ID username','За ніком Arclet ID')}</label>
      <div className="test-group-input">
       <span className="test-group-handle"><span aria-hidden="true">@</span>
        <input id="test-group-nick" name="nick" maxLength={21} required autoComplete="off" autoCapitalize="none" spellCheck={false}
         value={nick} onChange={e=>setNick(e.currentTarget.value)} disabled={pending||full} placeholder={t('Tester username','Нік тестувальника')}/>
       </span>
       <button className={actionClass} disabled={pending||full||!nickPattern.test(nick.trim().replace(/^@/,''))}>{t('Add','Додати')}</button>
      </div>
     </form>
     <div className="test-group-link-option">
      <div><strong>{t('By invitation link','За посиланням')}</strong><p>{t('Single use. Expires in 7 days.','Одна активація. Діє 7 днів.')}</p></div>
      <button type="button" className={actionClass} disabled={pending||full} onClick={e=>create(e.currentTarget)}>＋ {t('Create link','Створити посилання')}</button>
     </div>
    </div>
    <p>{t('An active link reserves one seat until it is used, expires or is revoked.','Активне посилання резервує одне місце до використання, завершення строку дії або відкликання.')}</p>
    {full&&<p className="test-group-full">{t('The group is full. Revoke a link or remove a tester to free a seat.','Група заповнена. Відкличте посилання або доступ тестувальника, щоб звільнити місце.')}</p>}
    {notice&&<p role="status">{notice}</p>}
    {!dialog&&error&&<AsyncState kind="error" retry={{label:t('Refresh','Оновити'),className:actionClass,onClick:()=>{setError('');refresh()}}}>{error}</AsyncState>}
   </div>
   <div className="release-card test-group-members">
    <div className="test-group-heading"><h3>{t('Group members','Учасники групи')}</h3><span>{group.members}</span></div>
    {members.length?<ul>{members.map(name=><li key={name}>
     <span className="test-group-person"><span aria-hidden="true">{name.slice(0,2).toLocaleUpperCase(language)}</span><strong>@{name}</strong></span>
     <button type="button" className={actionClass+' test-group-plain'} aria-label={t('Revoke access for @','Відкликати доступ @')+name}
      disabled={pending} onClick={e=>open({kind:'member',nick:name},e.currentTarget)}>{revoke}</button>
    </li>)}</ul>:<p>{t('No group members yet.','Ще немає учасників.')}</p>}
   </div>
   <div className="release-card test-group-links">
    <div className="test-group-heading"><h3>{t('Active links','Активні посилання')}</h3><span>{group.invites.length}</span></div>
    {group.invites.length?<ul>{group.invites.map(invite=>{
     const token=issued.get(invite.id)
     return <li key={invite.id}>
      <div><strong>{t('Invitation #','Запрошення №')}{invite.id}</strong>
       <small>{t('Expires ','Діє до ')}<time dateTime={invite.expires_at}>{new Date(invite.expires_at).toLocaleString(language,{dateStyle:'medium',timeStyle:'short'})}</time></small>
      </div>
      <div className="test-group-actions">
       {token&&<button type="button" className={actionClass} aria-label={t('Copy invitation #','Копіювати запрошення №')+invite.id}
        disabled={pending} onClick={e=>open({kind:'link',token},e.currentTarget)}>{t('Copy','Копіювати')}</button>}
       <button type="button" className={actionClass+' test-group-plain'} aria-label={t('Revoke invitation #','Відкликати запрошення №')+invite.id}
        disabled={pending} onClick={e=>open({kind:'revoke',id:invite.id},e.currentTarget)}>{revoke}</button>
      </div>
     </li>
    })}</ul>:<p>{t('No active invitation links.','Немає активних посилань.')}</p>}
    {!!group.invites.some(i=>!issued.has(i.id))&&<p>{t('Links can only be copied on the page that created them. Revoke and create a new link if needed.','Посилання можна скопіювати лише зі сторінки, де його створили. За потреби відкличте його та створіть нове.')}</p>}
   </div>
  </div>}
  <ModalFrame open={!!dialog} opener={opener.current} className="test-group-dialog" labelledBy="test-group-dialog-title"
   blockDismiss={pending} onDismiss={()=>{setDialog(undefined);setError('')}}>{close=>dialog&&<>
    <h3 id="test-group-dialog-title">{dialogTitle}</h3>
    <p>{dialogCopy}</p>
    {dialog.kind==='share'&&<div className="test-group-dialog-field">
     <span>{buildLabel}</span>
     <Dropdown label={buildLabel} value={selected} onChange={setSelected} disabled={pending}
      options={eligible.map(b=>({value:b.sha512,label:version(b)+' · '+t('Not shared','Ще не надіслано')}))}/>
    </div>}
    {dialog.kind==='link'&&<label className="test-group-dialog-field">
     {t('Invitation link','Посилання на запрошення')}
     <span className="test-group-input">
      <input ref={urlField} type="text" readOnly value={url} onFocus={e=>e.currentTarget.select()}/>
      <button type="button" className={actionClass} onClick={async()=>{
       try{await navigator.clipboard.writeText(url);setCopied(true)}
       catch{urlField.current?.focus();urlField.current?.select()}
      }}>{copied?t('Copied','Скопійовано'):t('Copy','Копіювати')}</button>
     </span>
    </label>}
    {error&&<p role="alert">{error}</p>}
    <div className="test-group-actions">
     <button type="button" data-dialog-focus className={actionClass} onClick={close} disabled={pending}>{t('Close','Закрити')}</button>
     {dialog.kind!=='link'&&<button type="button" className={actionClass+' primary'} disabled={pending||dialog.kind==='share'&&!selectedBuild}
      onClick={confirm}>{dialog.kind==='share'?send:revoke}</button>}
    </div>
   </>}</ModalFrame>
 </section>
}
