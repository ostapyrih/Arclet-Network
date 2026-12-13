import {Developer} from './developer'
import {DeveloperCLI} from './developer-cli'
import {Social} from './social'
import {Companion} from "./companion"
import {useEffect, useState, FormEvent} from 'react'
import {createRoot} from 'react-dom/client'
import './app.css'

type Account = {nick: string; recovery?: string}
const labels = {login:'Sign in', register:'Create an Arclet ID', recover:'Recover account', approve:'Confirm code', logout:'Sign out'}
type Mode = keyof typeof labels
async function request(op:Mode|'me', body:Record<string,string>={}):Promise<Account> {
  const res = await fetch('/api/v1/id/'+op, {method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify(body)})
  if (!res.ok) {
    if(res.status===409) throw Error('That username is already taken.')
    if(res.status===429) throw Error('Too many attempts. Try again in a minute.')
    if(res.status===401) throw Error(op==='approve'?'The code is invalid or the session has expired.':'Check your username, password, and recovery code.')
    throw Error('The service is temporarily unavailable.')
  }
  return res.json()
}

const developer=location.pathname.startsWith('/developer/')
const cli=location.pathname==='/developer/cli/'
const social=location.pathname==='/social/'
const shop=location.pathname==='/'
const game=new URLSearchParams(location.search).get('game')
const back=game?'/#'+encodeURIComponent(game):'/'
document.title=developer?'Developer Console · Arclet':shop?'Arclet Store':social?'Profile · Arclet':'Consoles · Arclet'
function App(){
  const [mode,setMode]=useState<Mode>('login')
  const [user,setUser]=useState<Account>()
  const [busy,setBusy]=useState(true)
  const [message,setMessage]=useState('')
  const [done,setDone]=useState(false)
  const change=(next:Mode)=>{setMode(next);setMessage('');setDone(false)}
  useEffect(()=>{
    request('me').then(account=>{setUser(account);change('approve')}).catch(()=>{}).finally(()=>setBusy(false))
  },[])
  useEffect(()=>{
    if(!developer&&!shop&&!social&&game&&user&&!user.recovery)location.replace(back)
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
    }catch(error){setMessage(error instanceof Error?error.message:'Connection unavailable')}
    finally{setBusy(false)}
  }
  return <>
    <header className="site-header">
      <a className="brand" href="/"><svg width="40" height="32" viewBox="0 0 10 8" aria-hidden="true"><path fill="currentColor" fillRule="evenodd" d="M3 0h4v1h1v2h1v2h1v3H7V6H3v2H0V5h1V3h1V1h1zM4 3v2h2V3z"/></svg>Arclet <span>Store</span></a>
      <nav className="site-nav" aria-label="Main navigation">
        <a href={shop?'/':back} aria-current={shop?'page':undefined}>Store</a>
        <a href="/social/" aria-current={social?'page':undefined}>Profile</a>
        <a href="/id/" aria-current={!developer&&!shop&&!social?'page':undefined}>Consoles</a>
        <a href="/developer/" aria-current={developer?'page':undefined}>Developers</a>
      </nav>
    </header>
    {(developer||social)&&user&&!user.recovery?<div className="profile-page">
      <div className="profile-heading"><h1>{developer?'Developer Console':'Profile'}</h1><button className="link" disabled={busy} onClick={()=>submit('logout')}>Sign out</button></div>
      {message&&<p role="alert">{message}</p>}
      {cli?<DeveloperCLI key={user.nick} nick={user.nick}/>:developer?<Developer key={user.nick}/>:<Social key={user.nick} me={user.nick}/>}
    </div>:shop?<Companion key={user?.nick} nick={user?.nick} shop/>:<div className="identity">
    <section>
      {user && <div className="account">@{user.nick}<button className="link" disabled={busy} onClick={()=>submit('logout')}>Sign out</button></div>}
      {user?.recovery ? <>
        <h1>Save your recovery code</h1>
        <p>This code is shown only once. Save it in your password manager to recover your account without email.</p>
        <code>{user.recovery}</code>
        <button onClick={()=>setUser({nick:user.nick})}>I saved the code</button>
      </> : done ? <>
        <h1>Code confirmed</h1>
        <p>On your console, select Check, verify the username @{user?.nick}, and confirm the link.</p>
        <button onClick={()=>change('approve')}>Link another console</button>
      </> : <>
         <h1>{user?'Link a console':mode==='login'?'Sign in to Arclet ID':labels[mode]}</h1>
          {!user&&mode==='login'&&<p>{cli?'Sign in to Arclet ID to authorize the CLI.':developer?'Sign in to open the Developer Console.':social?'Sign in to see your profile, friends, and achievements.':'Sign in to link a console and manage games.'}</p>}
        <form key={mode} onSubmit={e=>submit(mode,e)}>
          {user ? <>
            <p>Enter the code from Players → Arclet ID on your console. It expires after 5 minutes. Use only a code from your own console.</p>
            <label>Console code<input name="code" autoComplete="one-time-code" pattern="[a-fA-F0-9]{8}" placeholder="xxxxxxxx" required maxLength={8}/></label>
          </> : <>
            <label>Username<input name="nick" required autoComplete="username" pattern="[a-zA-Z0-9_]{3,20}" placeholder="3–20 letters, digits, or underscores"/></label>
            {mode==='register' && <label>Email (optional)<input name="email" type="email" maxLength={254} autoComplete="email"/></label>}
            {mode==='recover' && <label>Recovery code<input name="recovery" type="password" required pattern="[a-fA-F0-9]{32}" autoComplete="off"/></label>}
            <label>{mode==='recover'?'New password':'Password'}<input name="password" required type="password" minLength={10} maxLength={63} placeholder="At least 10 characters" autoComplete={mode==='login'?'current-password':'new-password'}/></label>
          </>}
          <button disabled={busy}>{busy?'Please wait…':labels[mode]}</button>
        </form>
        {!user && <nav>{(['login','register','recover'] as const).filter(m=>m!==mode).map(m=>
          <button className="link" key={m} disabled={busy} onClick={()=>change(m)}>{labels[m]}</button>)}</nav>}
      </>}
      {message && <p role="alert">{message}</p>}
    </section>
    {user && !user.recovery && <Companion key={user.nick} nick={user.nick}/>}
    </div>}
  </>
}
createRoot(document.getElementById('root')!).render(<App/>)
