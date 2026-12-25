import {apiFetch} from './api'
import {useEffect,useRef,useState,type FormEvent,type MouseEvent,type ReactNode} from 'react'
import {DeveloperCLI} from './developer-cli'
import {openDeveloperPage} from './developer-navigation'
import {hasPixelAvatar,PixelAvatar} from './pixel-avatar'
import {t} from './language'
import {pageURL} from './site-hosts'
import {utf8Bytes} from './utf8-limit'
import './account-settings.css'

const settingsPath='/id/account/'
export const accountSettingsTitle=t('Account settings','Налаштування акаунта')
type Tab='profile'|'security'|'cli'
type Identity={nick:string;avatar?:string}
type ProfileData={nick:string;display_name:string;email:string}
type AccountResult={'account-settings':ProfileData;'account-profile':ProfileData;'account-password':Record<string,never>}
type AccountOp=keyof AccountResult
class SettingsError extends Error {
  constructor(readonly code:string){super(code)}
}

async function request<Op extends AccountOp>(op:Op, body:Record<string,string>, signal:AbortSignal):Promise<AccountResult[Op]>{
  const res=await apiFetch('/api/v1/id/'+op,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body),cache:'no-store',signal})
  if(res.status===401)throw new SettingsError('signed_out')
  if(res.status===429)throw new SettingsError('busy')
  if(!res.ok){
    const data=await res.json().catch(()=>({}))
    throw new SettingsError(data?.error||'unavailable')
  }
  return res.json()
}

const title={
  profile:t('Profile','Профіль'),
  security:t('Security','Безпека'),
  cli:t('CLI access','Доступ до CLI'),
}
const icons:Record<Tab|'key'|'lock'|'eye'|'hide',string>={
  profile:'M16 8a4 4 0 1 1-8 0 4 4 0 0 1 8 0ZM4 21v-2a5 5 0 0 1 5-5h6a5 5 0 0 1 5 5v2',
  security:'M12 2c3 2 6 3 9 3v7c0 5-5 8-9 10-4-2-9-5-9-10V5q4.5 0 9-3ZM8 12l3 3 5-6',
  cli:'M4 5l7 7-7 7m9 0h8',
  key:'M21 7a5 5 0 0 1-6.8 4.65l-2.7 2.7V17H9v2.5H6.5V22H2v-4.5L9.35 10.1A5 5 0 1 1 21 7Zm-4-1h.01',
  lock:'M7 10V7a5 5 0 0 1 10 0v3M5 10h14v11H5zM12 14v3',
  eye:'M2 12s4-7 10-7 10 7 10 7-4 7-10 7-10-7-10-7Zm13 0a3 3 0 1 0-6 0 3 3 0 0 0 6 0Z',
  hide:'m2 2 20 20M10.5 5.1C11 5 11.5 5 12 5c6 0 10 7 10 7s-1.2 2.2-3.5 4M6.4 6.4C3.6 8.2 2 12 2 12s4 7 10 7c1.7 0 3.2-.5 4.5-1.2',
}
function AccountIcon({name,size=18}:{name:keyof typeof icons;size?:number}){
  return <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.85" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d={icons[name]}/></svg>
}
function readTab(route:string):Tab{
  const tab=new URL(route,location.origin).searchParams.get('tab')
  return tab==='security'||tab==='cli'?tab:'profile'
}
function tabLink(tab:Tab){
  return settingsPath+(tab==='profile'?'':'?tab='+tab)
}
function followTab(event:MouseEvent<HTMLAnchorElement>){
  if(event.defaultPrevented||event.button!==0||event.ctrlKey||event.metaKey||event.shiftKey||event.altKey)return
  event.preventDefault()
  const url=event.currentTarget.href
  if(url!==location.href)openDeveloperPage(url)
}
export function AccountSettings({user,route,legacy,onSignedOut}:{user:Identity;route:string;legacy:boolean;onSignedOut:()=>void}){
  const active=legacy?'cli':readTab(route)
  // Keep the draft name/email while switching panels, but never keep passwords
  // or render the CLI (which makes a private request) until it is visible.
  const [profileVisited,setProfileVisited]=useState(active==='profile')
  useEffect(()=>{if(active==='profile')setProfileVisited(true)},[active])
  return <div className="account-settings">
    <div className="account-settings-heading"><p>Arclet ID</p><h1>{accountSettingsTitle}</h1></div>
    <div className="account-settings-layout">
      <nav className="account-settings-nav" aria-label={accountSettingsTitle}>
        {(Object.keys(title) as Tab[]).map(tab=><a key={tab} href={pageURL(legacy&&tab==='cli'?'/developer/cli/':tabLink(tab))} onClick={legacy?undefined:followTab} aria-current={tab===active?'page':undefined}><AccountIcon name={tab}/>{title[tab]}</a>)}
      </nav>
      <div className="account-settings-content">
        {!legacy&&(profileVisited||active==='profile')&&<section className="account-panel" hidden={active!=='profile'} aria-labelledby="account-profile-heading">
          <Profile user={user} onSignedOut={onSignedOut}/>
        </section>}
        {active==='security'&&<section className="account-panel" aria-labelledby="account-password-heading"><Security onSignedOut={onSignedOut}/></section>}
        {active==='cli'&&<section className="account-panel" aria-labelledby="account-cli-heading">
          <PanelHeading id="account-cli-heading" icon="cli" title={title.cli}
            summary={t('Terminal sessions last 30 days.','Кожен сеанс термінала діє 30 днів.')}/>
          <DeveloperCLI nick={user.nick} legacy={legacy} onSignedOut={onSignedOut}/>
        </section>}
      </div>
    </div>
  </div>
}

function PanelHeading({id,icon,title,summary}:{id:string;icon:'key'|'cli';title:string;summary:string}){
  return <div className="account-panel-heading">
    <span className="account-panel-icon"><AccountIcon name={icon} size={24}/></span>
    <div><h2 id={id}>{title}</h2><p>{summary}</p></div>
  </div>
}
function Feedback({error,message}:{error?:string;message?:string}){
  return <>{error&&<p className="account-feedback error" role="alert">{error}</p>}
    <div className="account-feedback success" role="status">{message}</div></>
}
function FormActions({canReset,canSave,busy,reset,label}:{canReset:boolean;canSave:boolean;busy:boolean;reset:()=>void;label:string}){
  return <div className="account-form-actions">
    <button className="account-button" type="button" onClick={reset} disabled={!canReset||busy}>{t('Cancel','Скасувати')}</button>
    <button className="account-button primary" type="submit" disabled={!canSave||busy}>{busy?t('Saving…','Зберігаємо…'):label}</button>
  </div>
}

const prompts={
  name:t('Use up to 64 characters. Control and direction override characters are not allowed.','До 64 символів, без керівних символів і примусової зміни напряму тексту.'),
  email:t('Enter a valid contact email address, or leave it blank.','Введіть дійсну контактну адресу або залиште поле порожнім.'),
  password:t('Use a new password of 10–63 UTF-8 bytes. Non-ASCII characters can take more than one byte.','Новий пароль має займати 10–63 байти UTF-8. Деякі символи займають більше одного байта.'),
  current:t('Enter your current password.','Введіть поточний пароль.'),
  incorrect:t('The current password is incorrect.','Поточний пароль неправильний.'),
  mismatch:t('The new passwords do not match.','Нові паролі не збігаються.'),
  busy:t('Too many attempts. Try again in a minute.','Забагато спроб. Спробуйте за хвилину.'),
  unavailable:t('The request could not be completed. Try again.','Не вдалося виконати запит. Спробуйте ще раз.'),
}
type Issue={field?:'name'|'email'|'current'|'new'|'confirm';text:string}

function feedbackIssue(error:unknown):Issue{
  switch(error instanceof SettingsError?error.code:''){
    case 'invalid_name':return {field:'name',text:prompts.name}
    case 'invalid_email':return {field:'email',text:prompts.email}
    case 'invalid_password_length':return {field:'new',text:prompts.password}
    case 'incorrect_password':return {field:'current',text:prompts.incorrect}
    case 'busy':return {text:prompts.busy}
    default:return {text:prompts.unavailable}
  }
}
function SettingsField({id,label,help,issue,children}:{id:string;label:ReactNode;help?:string;issue?:string;children:ReactNode}){
  return <div className="account-field">
    <label htmlFor={id}>{label}</label>{children}
    {help&&<small id={id+'-help'}>{help}</small>}
    {issue&&<small className="account-field-error" id={id+'-error'}>{issue}</small>}
  </div>
}
function description(id:string,hasHelp:boolean,hasError:boolean){
  return [hasHelp?id+'-help':'',hasError?id+'-error':''].filter(Boolean).join(' ')||undefined
}
function useLoadProfile(onSignedOut:()=>void){
  const [data,setData]=useState<ProfileData>()
  const [failed,setFailed]=useState(false)
  const [attempt,setAttempt]=useState(0)
  useEffect(()=>{
    const controller=new AbortController()
    void request('account-settings',{},controller.signal).then(result=>{
      if(!controller.signal.aborted)setData(result)
    }).catch(error=>{
      if(controller.signal.aborted)return
      if(error instanceof SettingsError&&error.code==='signed_out')onSignedOut()
      else setFailed(true)
    })
    return ()=>controller.abort()
  },[attempt,onSignedOut])
  return {data,failed,retry:()=>{setFailed(false);setAttempt(i=>i+1)},setData}
}
function useMutation(onSignedOut:()=>void){
  const controller=useRef<AbortController|null>(null)
  const [busy,setBusy]=useState(false)
  const [issue,setIssue]=useState<Issue>()
  const [message,setMessage]=useState('')
  useEffect(()=>()=>controller.current?.abort(),[])
  const clear=()=>{setIssue(undefined);setMessage('')}
  async function send<Op extends AccountOp>(op:Op,fields:Record<string,string>,success:(data:AccountResult[Op])=>void){
    if(controller.current)return
    const action=new AbortController()
    controller.current=action
    setBusy(true);clear()
    try{
      const payload=await request(op,fields,action.signal)
      if(!action.signal.aborted)success(payload)
    }catch(error){
      if(action.signal.aborted)return
      if(error instanceof SettingsError&&error.code==='signed_out')onSignedOut()
      else setIssue(feedbackIssue(error))
    }finally{
      if(controller.current===action)controller.current=null
      if(!action.signal.aborted)setBusy(false)
    }
  }
  return {busy,issue,setIssue,message,setMessage,clear,send}
}
function Profile({user,onSignedOut}:{user:Identity;onSignedOut:()=>void}){
  const {data,failed,retry,setData}=useLoadProfile(onSignedOut)
  const {busy,issue,setIssue,message,setMessage,clear,send}=useMutation(onSignedOut)
  const [name,setName]=useState<string>()
  const [email,setEmail]=useState<string>()
  const nameInput=useRef<HTMLInputElement>(null)
  const emailInput=useRef<HTMLInputElement>(null)
  const value=name??data?.display_name??''
  const contact=email??data?.email??''
  const dirty=!!data&&(value.trim()!==data.display_name||contact.trim()!==data.email)
  const edited=!!data&&(value!==data.display_name||contact!==data.email)
  const nameError=issue?.field==='name'?issue.text:undefined
  const emailError=issue?.field==='email'?issue.text:undefined
  const reset=()=>{setName(undefined);setEmail(undefined);clear()}
  useEffect(()=>{
    if(nameError)nameInput.current?.focus()
    if(emailError)emailInput.current?.focus()
  },[nameError,emailError])

  function submit(e:FormEvent<HTMLFormElement>){
    e.preventDefault()
    if(!dirty||busy)return
    const trimmed=value.trim(), address=contact.trim()
    if([...trimmed].length>64||utf8Bytes(trimmed)>256){
      setIssue({field:'name',text:prompts.name});return
    }
    if(utf8Bytes(address)>254||emailInput.current?.validity.typeMismatch){
      setIssue({field:'email',text:prompts.email});return
    }
    void send('account-profile',{display_name:trimmed,email:address},saved=>{
      setData(saved);setName(undefined);setEmail(undefined)
      setMessage(t('Profile saved.','Зміни профілю збережено.'))
    })
  }
  return <>
    <div className="account-panel-heading account-profile-heading">
      <span className="account-avatar" aria-hidden="true">{user.avatar&&hasPixelAvatar(user.avatar)?<PixelAvatar code={user.avatar} decorative/>:user.nick[0].toUpperCase()}</span>
      <div><h2 id="account-profile-heading">{title.profile}</h2>
        <div className="account-identity"><strong>@{user.nick}</strong><span><AccountIcon name="lock" size={14}/>{t('Username can’t be changed','Нік змінити не можна')}</span></div>
      </div>
    </div>
    {failed?<><p role="alert" className="account-feedback error">{t('Could not load your profile.','Не вдалося завантажити профіль.')}</p>
      <button className="account-button" type="button" onClick={retry}>{t('Retry','Повторити')}</button></>:
      !data?<p role="status">{t('Loading profile…','Завантажуємо профіль…')}</p>:
      <form className="account-form" onSubmit={submit} noValidate aria-busy={busy}>
        <SettingsField id="account-name" label={t('Display name','Ім’я для показу')} issue={nameError}>
          <input id="account-name" ref={nameInput} value={value} onChange={e=>{setName(e.target.value);clear()}} autoComplete="nickname" disabled={busy}
            aria-invalid={!!nameError||undefined} aria-describedby={description('account-name',false,!!nameError)}/>
        </SettingsField>
        <SettingsField id="account-email" label={<>{t('Contact email','Контактна пошта')} <span>{t('(optional)','(необов’язково)')}</span></>} issue={emailError}
          help={t('Private. Not used for sign-in or account recovery.','Пошта приватна й не використовується для входу чи відновлення акаунта.')}>
          <input id="account-email" ref={emailInput} type="email" autoComplete="email" value={contact} onChange={e=>{setEmail(e.target.value);clear()}} disabled={busy}
            aria-invalid={!!emailError||undefined} aria-describedby={description('account-email',true,!!emailError)}/>
        </SettingsField>
        <Feedback error={issue&&!issue.field?issue.text:undefined} message={message}/>
        <FormActions canReset={edited||!!issue} canSave={dirty} busy={busy} reset={reset} label={t('Save changes','Зберегти зміни')}/>
      </form>}
  </>
}

function PasswordField({name,title,help,error,value,onChange,busy}:{name:'current'|'new'|'confirm';title:string;help?:string;error?:string;value:string;onChange:(v:string)=>void;busy:boolean}){
  const [visible,setVisible]=useState(false)
  const input=useRef<HTMLInputElement>(null)
  useEffect(()=>{if(error)input.current?.focus()},[error])
  useEffect(()=>{if(!value)setVisible(false)},[value])
  const id='account-pw-'+name
  return <SettingsField id={id} label={title} help={help} issue={error}>
    <div className="account-password-field">
      <input id={id} ref={input} type={visible?'text':'password'} value={value} onChange={e=>onChange(e.target.value)}
        autoComplete={name==='current'?'current-password':'new-password'} autoCapitalize="none" spellCheck={false} required disabled={busy}
        aria-invalid={!!error||undefined} aria-describedby={description(id,!!help,!!error)}/>
      <button type="button" aria-label={title+': '+t('show password','показати пароль')} aria-pressed={visible} aria-controls={id} onClick={()=>setVisible(!visible)} disabled={busy}>
        <AccountIcon name={visible?'hide':'eye'}/>
      </button>
    </div>
  </SettingsField>
}
function Security({onSignedOut}:{onSignedOut:()=>void}){
  const [current,setCurrent]=useState('')
  const [next,setNext]=useState('')
  const [confirm,setConfirm]=useState('')
  const {busy,issue,setIssue,message,setMessage,clear,send}=useMutation(onSignedOut)
  const reset=()=>{setCurrent('');setNext('');setConfirm('');clear()}
  function submit(e:FormEvent<HTMLFormElement>){
    e.preventDefault()
    if(busy)return
    clear()
    if(utf8Bytes(current)<10||utf8Bytes(current)>128){
      setIssue({field:'current',text:prompts.current});return
    }
    if(utf8Bytes(next)<10||utf8Bytes(next)>63){
      setIssue({field:'new',text:prompts.password});return
    }
    if(next!==confirm){setIssue({field:'confirm',text:prompts.mismatch});return}
    void send('account-password',{current_password:current,new_password:next},()=>{
      reset();setMessage(t('Password changed. You’re still signed in here.','Пароль змінено. У цьому браузері ви залишилися в акаунті.'))
    })
  }
  return <>
    <PanelHeading id="account-password-heading" icon="key" title={t('Change password','Зміна пароля')}
      summary={t('Changing your password signs you out on other browsers.','Після зміни пароля ви вийдете з акаунта в інших браузерах.')}/>
    <form className="account-form" onSubmit={submit} aria-busy={busy}>
      <PasswordField name="current" title={t('Current password','Поточний пароль')} value={current} onChange={v=>{setCurrent(v);clear()}} error={issue?.field==='current'?issue.text:undefined} busy={busy}/>
      <PasswordField name="new" title={t('New password','Новий пароль')} value={next} onChange={v=>{setNext(v);clear()}} error={issue?.field==='new'?issue.text:undefined} busy={busy}
        help={t('10–63 UTF-8 bytes.','10–63 байти UTF-8.')}/>
      <PasswordField name="confirm" title={t('Confirm new password','Підтвердження пароля')} value={confirm} onChange={v=>{setConfirm(v);clear()}} error={issue?.field==='confirm'?issue.text:undefined} busy={busy}/>
      <Feedback error={issue&&!issue.field?issue.text:undefined} message={message}/>
      <FormActions canReset={!!(current||next||confirm||issue)} canSave={!!(current&&next&&confirm)} busy={busy} reset={reset} label={t('Change password','Змінити пароль')}/>
    </form>
  </>
}
