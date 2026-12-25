import {apiFetch} from './api'
import {TesterInvite} from './test-group-invite'
import {invitePath,validTestInvite} from './test-group-api'
import {Actions} from './actions'
import {hasPixelAvatar,PixelAvatar} from './pixel-avatar'
import {ModalFrame} from './modal-frame'
import {Admin,adminTitle,type Role} from './admin'
import {Developer} from './developer'
import {followDeveloperLink,useDeveloperRoute} from './developer-navigation'
import {DeveloperDocsLink} from './developer-docs'
import {SiteFooter} from './site-footer'
import {pagePath,pageURL} from './site-hosts'
import {homePath,storePath,storeGamePath,storeInstallReturn} from './site-route'
import {AccountSettings,accountSettingsTitle} from './account-settings'
import {MyProfile,Social} from './social'
import {Companion} from "./companion"
import {language, setLanguage, t} from './language'
import {useEffect, useState, useRef, useCallback, FormEvent} from 'react'
import {createRoot} from 'react-dom/client'
import './app.css'
import './consoles.css'

type Account = {nick: string; avatar?:string; recovery?: string; role?: Role}
const labels = {login:t('Sign in','Увійти'), register:t('Create an Arclet ID','Створити Arclet ID'), recover:t('Recover account','Відновити обліковий запис'), approve:t('Confirm code','Підтвердити код'), logout:t('Sign out','Вийти')}
type Mode = keyof typeof labels
class SignedOut extends Error {}
async function request(op:Mode|'me', body:Record<string,string>={}):Promise<Account> {
  const res = await apiFetch('/api/v1/id/'+op, {method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify(body)})
  if (!res.ok) {
    if(op==='me'&&res.status===401)throw new SignedOut()
    if(res.status===409) throw Error(t('That username is already taken.','Це ім’я користувача вже зайняте.'))
    if(res.status===429) throw Error(t('Too many attempts. Try again in a minute.','Забагато спроб. Спробуйте за хвилину.'))
    if(res.status===401) throw Error(op==='approve'?t('The code is invalid or the session has expired.','Код недійсний або сеанс завершився.'):t('Check your username, password, and recovery code.','Перевірте ім’я користувача, пароль і код відновлення.'))
    throw Error(t('The service is temporarily unavailable.','Сервіс тимчасово недоступний.'))
  }
  return res.json()
}

const page=pagePath()
const testerInvite=page===invitePath
const inviteToken=testerInvite?location.hash.slice(1):''
// A bearer invitation belongs only to this page's memory. Its fragment
// never reaches the server, and clearing it avoids leaving it in history.
if(testerInvite&&location.hash)history.replaceState(history.state,'',location.pathname+location.search)
const developer=!testerInvite&&page.startsWith('/developer/')
const admin=page.startsWith('/admin/')
const profile=page==='/profile/'
const settings=page==='/id/account/'
const social=page==='/social/'
const shop=page===storePath
const publicPage=shop
const returnGame=storeInstallReturn(page,location.search)
const back=pageURL(storeGamePath(returnGame))
const developerTitle=t('Developer Console','Кабінет розробника')
const profileTitle=t('My profile','Мій профіль')
const communityTitle=t('Community','Спільнота')
const consolesTitle=t('Consoles','Консолі')
document.documentElement.lang=language
document.title=shop?'Arclet Store':`${testerInvite?t('Test group invitation','Запрошення до тестової групи'):settings?accountSettingsTitle:developer?developerTitle:admin?adminTitle:profile?profileTitle:social?communityTitle:consolesTitle} · Arclet`
function changeLanguage(next:string){
 if(language===next)return
 // The deliberate locale switch reloads the document. Carry the in-flight
 // invitation through its fragment, which is consumed again at startup.
 if(testerInvite&&validTestInvite(inviteToken))history.replaceState(history.state,'',location.pathname+location.search+'#'+inviteToken)
 setLanguage(next)
}
function App(){
  const route=useDeveloperRoute()
  const path=route.split('?')[0]
  const legacyCLI=path==='/developer/cli/'
  const accountPage=legacyCLI||settings
  const [linkOpen,setLinkOpen]=useState(false)
  const linkOpener=useRef<HTMLButtonElement>(null)
  const [mode,setMode]=useState<Mode>('login')
  const [user,setUser]=useState<Account>()
  const [busy,setBusy]=useState(false)
  const [session,setSession]=useState<'checking'|'ready'|'failed'>('checking')
  const [message,setMessage]=useState('')
  const [done,setDone]=useState(false)
  const signedIn=user&&!user.recovery
  const onSignedOut=useCallback(()=>{
    setUser(undefined);setMode('login');setDone(false);setSession('ready')
    setMessage(t('Your session expired. Sign in again.','Сеанс завершився. Увійдіть знову.'))
  },[])
  const change=(next:Mode)=>{setMode(next);setMessage('');setDone(false)}
  function openLinkDialog(trigger:HTMLButtonElement){
    linkOpener.current=trigger
    change('approve')
    setLinkOpen(true)
  }
  async function checkSession(){
    setSession('checking')
    try{
      setUser(await request('me'))
      change('approve')
      setSession('ready')
    }catch(error){
      setSession(error instanceof SignedOut?'ready':'failed')
    }
  }
  useEffect(()=>{void checkSession()},[])
  useEffect(()=>{
    if(returnGame&&user&&!user.recovery)location.replace(back)
  },[user])
  async function submit(op:Mode, event?:FormEvent<HTMLFormElement>){
    event?.preventDefault()
    if(busy)return
    const values=event?Object.fromEntries(new FormData(event.currentTarget)) as Record<string,string>:{}
    setBusy(true);setMessage('')
    try{
      const data=await request(op,values)
      if(op==='logout'){setUser(undefined);change('login')}
      else if(op==='approve'){setDone(true)}
      else {setUser(data);change('approve')}
    }catch(error){setMessage(error instanceof Error?error.message:t('Connection unavailable','Немає з’єднання'))}
    finally{setBusy(false)}
  }
  return <>
    <header className="arc-header">
      <a className="brand" href={pageURL(language==='uk'?homePath+'?lang=uk':homePath)} aria-label={t('Arclet home','Головна Arclet')}><svg width="26" height="23" viewBox="0 0 10 8" aria-hidden="true"><path fill="currentColor" fillRule="evenodd" d="M3 0h4v1h1v2h1v2h1v3H7V6H3v2H0V5h1V3h1V1h1zM4 3v2h2V3z"/></svg>Arclet <span>{shop?'Store':'ID'}</span></a>
       <nav className="site-nav" aria-label={t('Main navigation','Головна навігація')}>
         <a href={back} aria-current={shop?'page':undefined}>{t('Store','Магазин')}</a>
         <a href={pageURL('/id/')} aria-current={!testerInvite&&!developer&&!admin&&!publicPage&&!social&&!profile&&!settings?'page':undefined}>{consolesTitle}</a>
         <a href={pageURL('/social/')} aria-current={social?'page':undefined}>{communityTitle}</a>
       </nav>
       <Actions label={t('Account menu','Меню акаунта')+(user?' · @'+user.nick:'')} trigger={<>
         <span className="arc-initial" aria-hidden="true">{user?.avatar&&hasPixelAvatar(user.avatar)
           ?<PixelAvatar code={user.avatar} decorative/>:user?.nick[0].toUpperCase()||'☰'}</span>
         {user?<span className="arc-account-nick" title={'@'+user.nick}>@{user.nick}</span>:
           <span className="arc-account-label">{t('Account','Акаунт')}</span>}
         <span className="arc-account-caret" aria-hidden="true">⌄</span>
       </>}>
        <a href={pageURL('/profile/')} aria-current={profile?'page':undefined}>{profileTitle}</a>
        <a href={pageURL('/developer/')} aria-current={developer&&!legacyCLI?'page':undefined}>{developerTitle}</a>
        {user?.role&&<a href={pageURL('/admin/')} aria-current={admin?'page':undefined}>{adminTitle}</a>}
        {signedIn&&<a href={pageURL('/id/account/')} aria-current={accountPage?'page':undefined}>{accountSettingsTitle}</a>}
        <div className="arc-language-row">
          <span aria-hidden="true">{t('Language','Мова')}</span>
          <div className="arc-language-switch" role="group" aria-label={t('Website language','Мова сайту')}>
            <button type="button" lang="en" aria-label="English" aria-pressed={language==='en'} disabled={!!user?.recovery}
              onClick={()=>changeLanguage('en')}>EN</button>
            <button type="button" lang="uk" aria-label="Українська" aria-pressed={language==='uk'} disabled={!!user?.recovery}
              onClick={()=>changeLanguage('uk')}>UK</button>
          </div>
        </div>
        {user?<button className="link" disabled={busy} onClick={()=>submit('logout')}>{labels.logout}</button>:session==='ready'&&<a href={pageURL('/id/')}>{labels.login}</a>}
       </Actions>
    </header>
    {!publicPage&&session==='checking'?<p role="status">{t('Loading…','Завантаження…')}</p>:
     !publicPage&&session==='failed'?<div className="identity"><section>
       <p role="alert">{t('Could not check your session.','Не вдалося перевірити сеанс.')}</p>
       <button onClick={()=>void checkSession()}>{t('Retry','Повторити')}</button>
     </section></div>:
     testerInvite&&(!validTestInvite(inviteToken)||signedIn)?<TesterInvite key={user?.nick} nick={user?.nick} token={inviteToken}/>:
     accountPage&&signedIn?<AccountSettings key={user.nick} user={user} route={route} legacy={legacyCLI} onSignedOut={onSignedOut}/>:
     (developer||admin||social||profile)&&user&&!user.recovery?<div className="profile-page" onClick={developer?followDeveloperLink:undefined}>
       {developer&&!legacyCLI&&<div className="profile-heading developer-profile-heading"><h1>{developerTitle}</h1><DeveloperDocsLink/></div>}
       {admin&&<div className="profile-heading"><h1>{adminTitle}</h1></div>}
      {message&&<p role="alert">{message}</p>}
      {developer?<Developer key={user.nick+":"+path} nick={user.nick}/>:admin?<Admin key={user.nick} role={user.role}/>:profile?<MyProfile key={user.nick} me={user.nick}
        onAvatarChange={avatar=>setUser(current=>current?.nick===user.nick?{...current,avatar}:current)}/>:<Social key={user.nick} me={user.nick}/>}
    </div>:shop?<>{message&&<p role="alert">{message}</p>}<Companion key={user?.nick} nick={user?.nick} shop/></>:signedIn?<>
      {message&&<p className="console-error" role="alert">{message}</p>}
      <Companion key={user.nick} nick={user.nick} link={openLinkDialog}/>
      <ModalFrame open={linkOpen} opener={linkOpener.current} className="install-dialog link-console" labelledBy="link-title"
        blockDismiss={busy} onDismiss={()=>{setLinkOpen(false);change('approve')}}>{close=>linkOpen&&<>
        {done ? <>
         <h2 id="link-title">{t('Code confirmed','Код підтверджено')}</h2>
         <p>{t(`On your console, select Check, verify the username @${user?.nick}, and confirm the link.`,`На консолі виберіть «Перевірити», звірте ім’я @${user?.nick} і підтвердьте прив’язку.`)}</p>
         <button onClick={()=>change('approve')}>{t('Link another console','Прив’язати ще одну консоль')}</button>
        </> : <>
          <h2 id="link-title">{t('Link a console','Прив’язати консоль')}</h2>
          <form onSubmit={e=>submit('approve',e)}>
             <p>{t('Enter the code from Players → Arclet ID on your console. It expires after 5 minutes. Use only a code from your own console.','Введіть код із меню «Гравці → Arclet ID» на вашій консолі. Він діє 5 хвилин. Використовуйте лише код зі своєї консолі.')}</p>
             <label>{t('Console code','Код консолі')}<input data-dialog-focus name="code" autoComplete="one-time-code" pattern="[a-fA-F0-9]{8}" placeholder="xxxxxxxx" required maxLength={8}/></label>
             <button disabled={busy}>{labels.approve}</button>
          </form>
        </>}
        {message&&<p role="alert">{message}</p>}
        <button type="button" className="link" disabled={busy} onClick={close}>{t('Close','Закрити')}</button>
      </>}</ModalFrame>
    </>:<div className="identity">
    <section>
      {user?.recovery ? <>
         <h1>{t('Save your recovery code','Збережіть код відновлення')}</h1>
         <p>{t('This code is shown only once. Save it in your password manager to recover your account without email.','Цей код показується лише раз. Збережіть його в менеджері паролів, щоб відновити обліковий запис без електронної пошти.')}</p>
        <code>{user.recovery}</code>
         <button onClick={()=>setUser({nick:user.nick,avatar:user.avatar})}>{t('I saved the code','Код збережено')}</button>
      </> : <>
          <h1>{mode==='login'?t('Sign in to Arclet ID','Увійти в Arclet ID'):labels[mode]}</h1>
           {!user&&mode==='login'&&<p>{legacyCLI?t('Sign in to Arclet ID to authorize the CLI.','Увійдіть в Arclet ID, щоб авторизувати CLI.'):settings?t('Sign in to manage your account settings.','Увійдіть, щоб керувати налаштуваннями акаунта.'):developer?t('Sign in to open the Developer Console.','Увійдіть, щоб відкрити кабінет розробника.'):social?t('Sign in to open Community.','Увійдіть, щоб відкрити спільноту.'):testerInvite?t('Sign in to review this invitation. You will be asked to accept it next.','Увійдіть, щоб переглянути запрошення. Після входу ви зможете прийняти його.'):profile?t('Sign in to see your profile and achievements.','Увійдіть, щоб переглянути профіль і досягнення.'):t('Sign in to link a console and manage games.','Увійдіть, щоб прив’язати консоль і керувати іграми.')}</p>}
        <form key={mode} onSubmit={e=>submit(mode,e)}>
             <label>{t('Username','Ім’я користувача')}<input name="nick" required autoComplete="username" pattern="[a-zA-Z0-9_]{3,20}" placeholder={t('3–20 letters, digits, or underscores','3–20 латинських літер, цифр або _')}/></label>
             {mode==='register' && <label>{t('Email (optional)','Електронна пошта (необов’язково)')}<input name="email" type="email" maxLength={254} autoComplete="email"/></label>}
             {mode==='recover' && <label>{t('Recovery code','Код відновлення')}<input name="recovery" type="password" required pattern="[a-fA-F0-9]{32}" autoComplete="off"/></label>}
             <label>{mode==='recover'?t('New password','Новий пароль'):t('Password','Пароль')}<input name="password" required type="password" minLength={10} maxLength={63} placeholder={t('At least 10 characters','Щонайменше 10 символів')} autoComplete={mode==='login'?'current-password':'new-password'}/></label>
           <button disabled={busy}>{busy?t('Please wait…','Зачекайте…'):labels[mode]}</button>
        </form>
        {!user && <nav>{(['login','register','recover'] as const).filter(m=>m!==mode).map(m=>
          <button className="link" key={m} disabled={busy} onClick={()=>change(m)}>{labels[m]}</button>)}</nav>}
      </>}
      {message && <p role="alert">{message}</p>}
    </section>
    </div>}
    <SiteFooter/>
  </>
}
createRoot(document.getElementById('root')!).render(<App/>)
