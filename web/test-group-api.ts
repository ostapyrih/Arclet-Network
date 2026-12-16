import {t} from './language'

export const invitePath='/developer/tester-invite/'
export const validTestInvite=(value:string)=>/^[a-f0-9]{64}$/.test(value)
export type TestInvite={id:number;expires_at:string}
export type TestGroupState={limit:number;used:number;members:number;invites:TestInvite[]}
export type CreatedInvite=TestInvite & {token:string}

export async function testGroupAction<T>(action:string, fields:Record<string,string|number>):Promise<T|undefined>{
 const r=await fetch('/api/v1/id/developer',{method:'POST',headers:{'Content-Type':'application/json'},cache:'no-store',
  body:JSON.stringify({action,...fields})})
 if(r.status===401)throw Error(t('Your session expired. Sign in again and reopen the invitation if needed.','Сеанс завершився. Увійдіть знову та за потреби відкрийте запрошення повторно.'))
 if(action==='acceptInvite'&&(r.status===400||r.status===403||r.status===404||r.status===409))
  throw Error(t('Cannot join with this link. It may have expired, been used or been revoked. Ask the developer for a new one.','Не вдалося приєднатися. Посилання могло застаріти, бути використане або відкликане. Попросіть у розробника нове.'))
 if(r.status===403)throw Error(t('Only the project owner can do this.','Цю дію може виконати лише власник проєкту.'))
 if(r.status===409)throw Error(action==='invite'||action==='createInvite'
  ?t('Could not reserve a place. Check the Arclet ID or whether the group is full.','Не вдалося зарезервувати місце. Перевірте Arclet ID і чи є в групі вільне місце.')
  :t('This item has changed. Refresh the test group and try again.','Дані змінилися. Оновіть тестову групу й спробуйте ще раз.'))
 if(!r.ok)throw Error(t('Could not complete the request. Try again.','Не вдалося виконати запит. Спробуйте ще раз.'))
 const data=await r.json()
 return data.developer as T|undefined
}
