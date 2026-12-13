import {useEffect, useState} from 'react'
import type {FormEvent} from 'react'

type Login = {id:number; created_at:string; expires:string}

async function request(action:string, fields:Record<string,string|number>={}) {
  const response=await fetch('/api/v1/id/developer',{
    method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({action,...fields})
  })
  if(response.status===401)throw Error('The code is invalid or has expired. Run arclet login again.')
  if(response.status===429)throw Error('Too many attempts. Wait a minute and try again.')
  if(!response.ok)throw Error('The request failed. Try again.')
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
  useEffect(()=>{void refresh().catch(()=>setFailure('Could not load CLI sessions.'))},[])

  async function perform(action:string, fields:Record<string,string|number>, message:string) {
    setBusy(true)
    setFailure('')
    setMessage('')
    try{
      await request(action,fields)
      setMessage(message)
      await refresh()
    }catch(reason){
      setFailure(reason instanceof Error?reason.message:'Connection unavailable.')
    }finally{
      setBusy(false)
    }
  }

  function approve(event:FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form=event.currentTarget
    void perform('cliApprove',{code:String(new FormData(form).get('code'))},'Sign-in confirmed. Return to your terminal.')
    form.reset()
  }

  return <section className="developer">
    <a href="/developer/">← Projects</a>
    <h2>CLI sign-in</h2>
    <p>Confirm sign-in as <strong>@{nick}</strong>. Use the code shown after running <code>./arclet login</code> in your terminal.</p>
    <p>CLI access lasts 30 days and lets you upload private builds to your projects.</p>
    <form onSubmit={approve}>
      <label>Code from your terminal <input name="code" required pattern="[a-fA-F0-9]{8}" maxLength={8} autoComplete="off" spellCheck={false}/></label>
      <button disabled={busy}>Confirm sign-in</button>
    </form>
    {message&&<p role="status">{message}</p>}
    {failure&&<p role="alert">{failure}</p>}
    <h3>Active CLI sessions</h3>
    <button disabled={busy} onClick={()=>void refresh().catch(()=>setFailure('Could not load CLI sessions.'))}>Refresh</button>
    {logins?.length===0&&<p>No active sessions.</p>}
    {logins?.map(item=><p key={item.id}>#{item.id} · {new Date(item.created_at).toLocaleString('en')} · expires {new Date(item.expires).toLocaleDateString('en')}{' '}
      <button disabled={busy} onClick={()=>void perform('cliRevoke',{job:item.id},'Access revoked.')}>Revoke</button>
    </p>)}
  </section>
}
