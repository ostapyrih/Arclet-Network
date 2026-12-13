import {useEffect, useState} from 'react'
import type {FormEvent} from 'react'

type Login = {id:number; created_at:string; expires:string}

async function request(action:string, fields:Record<string,string|number>={}) {
  const response=await fetch('/api/v1/id/developer',{
    method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({action,...fields})
  })
  if(response.status===401)throw Error('Код недійсний або минуло 5 хвилин. Запусти arclet login ще раз.')
  if(response.status===429)throw Error('Забагато спроб. Зачекай хвилину.')
  if(!response.ok)throw Error('Не вдалося виконати дію. Спробуй ще раз.')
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
  useEffect(()=>{void refresh().catch(()=>setFailure('Не вдалося завантажити сесії CLI.'))},[])

  async function perform(action:string, fields:Record<string,string|number>, message:string) {
    setBusy(true)
    setFailure('')
    setMessage('')
    try{
      await request(action,fields)
      setMessage(message)
      await refresh()
    }catch(reason){
      setFailure(reason instanceof Error?reason.message:'Немає зв’язку.')
    }finally{
      setBusy(false)
    }
  }

  function approve(event:FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form=event.currentTarget
    void perform('cliApprove',{code:String(new FormData(form).get('code'))},'Підтверджено. Повернись у термінал.')
    form.reset()
  }

  return <section className="developer">
    <a href="/developer/">← Мої ігри</a>
    <h2>Вхід у CLI</h2>
    <p>Підтвердь вхід як <strong>@{nick}</strong>. Використовуй лише код, який щойно з’явився після <code>./arclet login</code> у твоєму терміналі.</p>
    <p>Доступ діє 30 днів і дозволяє завантажувати приватні збірки до твоїх проєктів.</p>
    <form onSubmit={approve}>
      <label>Код із термінала <input name="code" required pattern="[a-fA-F0-9]{8}" maxLength={8} autoComplete="off" spellCheck={false}/></label>
      <button disabled={busy}>Підтвердити вхід</button>
    </form>
    {message&&<p role="status">{message}</p>}
    {failure&&<p role="alert">{failure}</p>}
    <h3>Активні сесії CLI</h3>
    <button disabled={busy} onClick={()=>void refresh().catch(()=>setFailure('Не вдалося завантажити сесії CLI.'))}>Оновити</button>
    {logins?.length===0&&<p>Активних сесій немає.</p>}
    {logins?.map(item=><p key={item.id}>№{item.id} · {new Date(item.created_at).toLocaleString('uk-UA')} · до {new Date(item.expires).toLocaleDateString('uk-UA')}{' '}
      <button disabled={busy} onClick={()=>void perform('cliRevoke',{job:item.id},'Доступ відкликано.')}>Відкликати</button>
    </p>)}
  </section>
}
