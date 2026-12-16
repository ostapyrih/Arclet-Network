import {useEffect, useId, useState} from 'react'
import {language,t} from './language'
import type {FormEvent} from 'react'
import {cliDocsURL,cliShipURL} from './developer-docs'
import './developer-cli.css'

type Login = {id:number; created_at:string; expires:string}

async function request(action:string, fields:Record<string,string|number>={}) {
  const response=await fetch('/api/v1/id/developer',{
    method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({action,...fields})
  })
  if(response.status===401)throw Error(t('The code is invalid or has expired. Run arclet login again.','Код недійсний або прострочений. Запустіть arclet login ще раз.'))
  if(response.status===429)throw Error(t('Too many attempts. Wait a minute and try again.','Забагато спроб. Спробуйте за хвилину.'))
  if(!response.ok)throw Error(t('The request failed. Try again.','Не вдалося виконати запит. Спробуйте знову.'))
  return response.json()
}

export function DeveloperCLI({nick,legacy}:{nick:string;legacy:boolean}) {
  const [logins,setLogins]=useState<Login[]>()
  const [message,setMessage]=useState('')
  const [failure,setFailure]=useState('')
  const [busy,setBusy]=useState(false)

  async function refresh() {
    const data=await request('cliTokens')
    setLogins(data.developer||[])
  }
  const loadFailure=t('Could not load CLI sessions.','Не вдалося завантажити сеанси CLI.')
  useEffect(()=>{void refresh().catch(()=>setFailure(loadFailure))},[])

  async function perform(action:string, fields:Record<string,string|number>, message:string) {
    setBusy(true)
    setFailure('')
    setMessage('')
    try{
      await request(action,fields)
      setMessage(message)
      await refresh()
    }catch(reason){
      setFailure(reason instanceof Error?reason.message:t('Connection unavailable.','Немає з’єднання.'))
    }finally{
      setBusy(false)
    }
  }

  function approve(event:FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form=event.currentTarget
    void perform('cliApprove',{code:String(new FormData(form).get('code'))},t('Sign-in confirmed. Return to your terminal.','Вхід підтверджено. Поверніться до термінала.'))
    form.reset()
  }

  const access=t('CLI access','Доступ до CLI')
  return <div className="developer cli-settings">
    <h1>{t('Account settings','Налаштування акаунта')}</h1>
    <div className="cli-settings-layout">
      <nav className="cli-settings-nav" aria-label={t('Account settings','Налаштування акаунта')}>
        <a href="/profile/">{t('My profile','Мій профіль')}</a>
        <a href={legacy?location.pathname:'/id/account/'} aria-current="page">{access}</a>
      </nav>
      <section className="release-card cli-settings-panel">
        <h2>{access}</h2>
        <p>{t('Manage terminals connected to your Arclet ID. Sessions last 30 days.','Керуйте терміналами, під’єднаними до вашого Arclet ID. Сеанси діють 30 днів.')}</p>
        {legacy&&<div className="cli-approve">
          <h3>{t('CLI sign-in','Вхід у CLI')}</h3>
          <p>{t('Confirm the code from your own terminal as','Підтвердьте код зі свого термінала як')} <strong>@{nick}</strong>.</p>
          <form onSubmit={approve}>
            <label>{t('Code from your terminal','Код із термінала')} <input name="code" required pattern="[a-fA-F0-9]{8}" maxLength={8}
              autoComplete="off" spellCheck={false}/></label>
            <button type="submit" className="release-action primary" disabled={busy}>{t('Confirm sign-in','Підтвердити вхід')}</button>
          </form>
        </div>}
        {message&&<p role="status">{message}</p>}
        {failure&&<p role="alert">{failure}</p>}
        <div className="cli-section-header">
          <h3>{t('Active CLI sessions','Активні сеанси CLI')}</h3>
          <button type="button" className="release-action" disabled={busy} onClick={()=>{
            setFailure('');void refresh().catch(()=>setFailure(loadFailure))
          }}>{t('Refresh','Оновити')}</button>
        </div>
        {!logins&&!failure&&<p role="status">{t('Loading sessions…','Завантаження сеансів…')}</p>}
        {logins?.length===0&&<p>{t('No active sessions.','Активних сеансів немає.')}</p>}
        {!!logins?.length&&<ul className="cli-sessions">{logins.map(item=><li key={item.id}>
          <div><strong>{t('CLI session','Сеанс CLI')} #{item.id}</strong>
            <small>{t('Connected','Під’єднано')}{' '}<time dateTime={item.created_at}>{new Date(item.created_at).toLocaleString(language)}</time></small>
            <small>{t('Expires','Діє до')}{' '}<time dateTime={item.expires}>{new Date(item.expires).toLocaleDateString(language)}</time></small>
          </div>
          <button type="button" className="release-action" disabled={busy} onClick={()=>void perform('cliRevoke',{job:item.id},t('Access revoked.','Доступ відкликано.'))}>{t('Revoke','Відкликати')}</button>
        </li>)}</ul>}
        <p className="cli-connect">{t('To connect a terminal, run','Щоб під’єднати термінал, запустіть')} <code>arclet login</code>{' '}
          {t('and confirm the code in your browser.','і підтвердьте код у браузері.')}</p>
        <div className="cli-link-row">
          {!legacy&&<a href="/developer/cli/">{t('Enter terminal code','Ввести код із термінала')}</a>}
          <a href={cliDocsURL}>{t('CLI documentation','Документація CLI')} <span aria-hidden="true">↗</span></a>
        </div>
      </section>
    </div>
  </div>
}
export function BuildCLIUpload({game,networkArg,busy,onUpload}:{game:string;networkArg:string;busy:boolean;onUpload:()=>void}){
  const [open,setOpen]=useState(false)
  const [copy,setCopy]=useState<'ready'|'copied'|'failed'>('ready')
  const id=useId()
  const network=networkArg?' --network '+JSON.stringify(location.origin):''
  const command=`arclet login${network}\narclet upload build/${game}.arc${network}`
  return <>
    <div className="cli-build-actions">
      <button type="button" className="release-action primary" disabled={busy} onClick={onUpload}>{t('↑ Upload build','↑ Завантажити збірку')}</button>
      <button type="button" className="release-action" aria-controls={id} aria-expanded={open} onClick={()=>setOpen(!open)}><span aria-hidden="true">&gt;_ </span>{t('Upload via CLI','Завантажити через CLI')}</button>
    </div>
    <div className="cli-build-disclosure" id={id} hidden={!open}>
      <strong>{t('Upload from your terminal','Завантажте збірку з термінала')}</strong>
      <p>{t('From your project directory, sign in and approve the code in the browser. Then upload the built package. Adjust the example path if your file is elsewhere.','У теці проєкту увійдіть і підтвердьте код у браузері. Потім завантажте готовий пакет. Якщо файл збережено в іншій теці, змініть шлях у прикладі.')}</p>
      <pre><code>{command}</code></pre>
      <div className="cli-build-actions">
        <a href={cliShipURL}>{t('CLI upload guide','Як завантажити збірку через CLI')} <span aria-hidden="true">↗</span></a>
        <button type="button" className="release-action" onClick={async()=>{
          try{await navigator.clipboard.writeText(command);setCopy('copied')}catch{setCopy('failed')}
        }}>{t('Copy commands','Копіювати команди')}</button>
      </div>
      <span role="status">{copy==='copied'?t('Commands copied.','Команди скопійовано.'):copy==='failed'?t('Could not copy. Select the commands and copy them manually.','Не вдалося скопіювати. Виділіть команди й скопіюйте їх вручну.'):''}</span>
    </div>
  </>
}
