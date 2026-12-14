import {useEffect, useState} from 'react'
import {language,t} from './language'
import type {FormEvent} from 'react'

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

export function DeveloperCLI({nick}:{nick:string}) {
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

  return <section className="developer">
    <a href="/developer/">← {t('Projects','Проєкти')}</a>
    <h2>{t('CLI sign-in','Вхід у CLI')}</h2>
    <p>{t('Confirm sign-in as','Підтвердьте вхід як')} <strong>@{nick}</strong>. {t('Use the code shown after running','Використайте код, який з’явився після запуску')} <code>./arclet login</code> {t('in your terminal.','у вашому терміналі.')}</p>
    <p>{t('CLI access lasts 30 days and lets you upload private builds and sync SDK settings, draft listing text and images for your projects.','Доступ до CLI діє 30 днів і дозволяє завантажувати приватні збірки й синхронізувати налаштування SDK, тексти й зображення чернеток ваших ігор.')}</p>
    <form onSubmit={approve}>
      <label>{t('Code from your terminal','Код із термінала')} <input name="code" required pattern="[a-fA-F0-9]{8}" maxLength={8} autoComplete="off" spellCheck={false}/></label>
      <button disabled={busy}>{t('Confirm sign-in','Підтвердити вхід')}</button>
    </form>
    {message&&<p role="status">{message}</p>}
    {failure&&<p role="alert">{failure}</p>}
    <h3>{t('Active CLI sessions','Активні сеанси CLI')}</h3>
    <button disabled={busy} onClick={()=>void refresh().catch(()=>setFailure(loadFailure))}>{t('Refresh','Оновити')}</button>
    {logins?.length===0&&<p>{t('No active sessions.','Активних сеансів немає.')}</p>}
    {logins?.map(item=><p key={item.id}>#{item.id} · {new Date(item.created_at).toLocaleString(language)} · {t('expires','діє до')} {new Date(item.expires).toLocaleDateString(language)}{' '}
      <button disabled={busy} onClick={()=>void perform('cliRevoke',{job:item.id},t('Access revoked.','Доступ відкликано.'))}>{t('Revoke','Відкликати')}</button>
    </p>)}
  </section>
}
