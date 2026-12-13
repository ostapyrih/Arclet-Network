import {Developer} from './developer'
import {DeveloperCLI} from './developer-cli'
import {Social} from './social'
import {Companion} from "./companion"
import {useEffect, useState, FormEvent} from 'react'
import {createRoot} from 'react-dom/client'
import './app.css'

type Account = {nick: string; recovery?: string}
const labels = {login:'Увійти', register:'Створити Arclet ID', recover:'Відновити доступ', approve:'Підтвердити код', logout:'Вийти'}
type Mode = keyof typeof labels
async function request(op:Mode|'me', body:Record<string,string>={}):Promise<Account> {
  const res = await fetch('/api/v1/id/'+op, {method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify(body)})
  if (!res.ok) {
    if(res.status===409) throw Error('Цей нік уже зайнятий.')
    if(res.status===429) throw Error('Забагато спроб. Спробуй за хвилину.')
    if(res.status===401) throw Error(op==='approve'?'Код недійсний або сеанс завершився.':'Перевір нік, пароль і код відновлення.')
    throw Error('Сервіс тимчасово недоступний.')
  }
  return res.json()
}

const developer=location.pathname.startsWith('/developer/')
const cli=location.pathname==='/developer/cli/'
const social=location.pathname==='/social/'
const shop=location.pathname==='/'
const game=new URLSearchParams(location.search).get('game')
const back=game?'/#'+encodeURIComponent(game):'/'
document.title=developer?'Розробнику · Arclet':shop?'Arclet Store':social?'Профіль · Arclet':'Консолі · Arclet'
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
    }catch(error){setMessage(error instanceof Error?error.message:'Немає зв’язку')}
    finally{setBusy(false)}
  }
  return <>
    <header className="site-header">
      <a className="brand" href="/"><svg width="40" height="32" viewBox="0 0 10 8" aria-hidden="true"><path fill="currentColor" fillRule="evenodd" d="M3 0h4v1h1v2h1v2h1v3H7V6H3v2H0V5h1V3h1V1h1zM4 3v2h2V3z"/></svg>Arclet <span>Store</span></a>
      <nav className="site-nav" aria-label="Основна навігація">
        <a href={shop?'/':back} aria-current={shop?'page':undefined}>Магазин</a>
        <a href="/social/" aria-current={social?'page':undefined}>Профіль</a>
        <a href="/id/" aria-current={!developer&&!shop&&!social?'page':undefined}>Консолі</a>
      <a href="/developer/" aria-current={developer?'page':undefined}>Розробнику</a>
      </nav>
    </header>
    {(developer||social)&&user&&!user.recovery?<div className="profile-page">
      <div className="profile-heading"><h1>{developer?'Кабінет розробника':'Профіль'}</h1><button className="link" disabled={busy} onClick={()=>submit('logout')}>Вийти</button></div>
      {message&&<p role="alert">{message}</p>}
      {cli?<DeveloperCLI key={user.nick} nick={user.nick}/>:developer?<Developer key={user.nick}/>:<Social key={user.nick} me={user.nick}/>}
    </div>:shop?<Companion key={user?.nick} nick={user?.nick} shop/>:<div className="identity">
    <section>
      {user && <div className="account">@{user.nick}<button className="link" disabled={busy} onClick={()=>submit('logout')}>Вийти</button></div>}
      {user?.recovery ? <>
        <h1>Збережи резервний код</h1>
        <p>Покажемо його лише раз. Збережи код у менеджері паролів. Він потрібен для відновлення без пошти.</p>
        <code>{user.recovery}</code>
        <button onClick={()=>setUser({nick:user.nick})}>Код збережено</button>
      </> : done ? <>
        <h1>Код підтверджено</h1>
        <p>На консолі вибери «Перевірити», звір нік @{user?.nick} та підтвердь прив’язку профілю.</p>
        <button onClick={()=>change('approve')}>Додати іншу консоль</button>
      </> : <>
         <h1>{user?'Прив’язати консоль':mode==='login'?'Вхід в Arclet ID':labels[mode]}</h1>
          {!user&&mode==='login'&&<p>{cli?'Увійди в Arclet ID, щоб підтвердити вхід у CLI.':developer?'Увійди, щоб відкрити кабінет розробника.':social?'Увійди, щоб відкрити профіль, друзів і досягнення.':'Увійди, щоб прив’язати консоль і керувати іграми.'}</p>}
        <form key={mode} onSubmit={e=>submit(mode,e)}>
          {user ? <>
            <p>Введи код зі своєї консолі у меню «Гравці → Arclet ID». Код діє 5 хвилин. Не вводь коди, отримані від інших людей.</p>
            <label>Код консолі<input name="code" autoComplete="one-time-code" pattern="[a-fA-F0-9]{8}" placeholder="xxxxxxxx" required maxLength={8}/></label>
          </> : <>
            <label>Нік<input name="nick" required autoComplete="username" pattern="[a-zA-Z0-9_]{3,20}" placeholder="3–20 літер A–Z, цифр або _"/></label>
            {mode==='register' && <label>Пошта (необов’язково)<input name="email" type="email" maxLength={254} autoComplete="email"/></label>}
            {mode==='recover' && <label>Резервний код<input name="recovery" type="password" required pattern="[a-fA-F0-9]{32}" autoComplete="off"/></label>}
            <label>{mode==='recover'?'Новий пароль':'Пароль'}<input name="password" required type="password" minLength={10} maxLength={63} placeholder="Щонайменше 10 символів" autoComplete={mode==='login'?'current-password':'new-password'}/></label>
          </>}
          <button disabled={busy}>{busy?'Зачекай…':labels[mode]}</button>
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
