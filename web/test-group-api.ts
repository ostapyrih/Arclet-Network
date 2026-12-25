import {apiFetch} from './api'
import {t} from './language'

export const invitePath='/developer/tester-invite/'
export const validTestInvite=(value:string)=>/^[a-f0-9]{64}$/.test(value)
export type TestInvite={id:number}
export type TestGroupState={limit:number;used:number;members:number;invites:TestInvite[]}
export type CreatedInvite=TestInvite & {token:string}

export async function testGroupAction<T>(action:string, fields:Record<string,string|number>):Promise<T|undefined>{
 const r=await apiFetch('/api/v1/id/developer',{method:'POST',headers:{'Content-Type':'application/json'},cache:'no-store',
  body:JSON.stringify({action,...fields})})
 if(r.status===409){
  const payload:unknown=await r.json().catch(()=>null)
  const code=payload&&typeof payload==='object'&&'error' in payload?payload.error:undefined
  if(code==='test group has no free seats')
   throw Error(t('The test group is full. A member must leave before anyone else can join.','Тестова група заповнена. Хтось має звільнити місце, щоб приєднався новий учасник.'))
  if(code==='too many active invite links')
   throw Error(t('Too many active links. Revoke one before creating a new link.','Забагато активних посилань. Відкличте одне, перш ніж створити нове.'))
 }
 if(r.status===401)throw Error(action==='invite'?
  t('Could not find that Arclet ID or add it to this group. Check the username and your session.','Не вдалося знайти цей Arclet ID або додати його до групи. Перевірте нік і сеанс.'):
  t('Your session expired or you do not have access. Sign in again if needed.','Сеанс завершився або немає доступу. За потреби увійдіть знову.'))
 if(action==='acceptInvite'&&(r.status===400||r.status===403||r.status===404||r.status===409))
  throw Error(t('Cannot join with this link. It may have been revoked or replaced. Ask the developer for an active link.','Не вдалося приєднатися. Посилання могли відкликати або замінити. Попросіть у розробника активне посилання.'))
 if(r.status===403)throw Error(t('Only the project owner can do this.','Цю дію може виконати лише власник проєкту.'))
 if(r.status===409)throw Error(action==='invite'
  ?t('Could not add this tester. Check the Arclet ID and whether the group is full.','Не вдалося додати тестувальника. Перевірте Arclet ID і чи є в групі вільне місце.')
  :action==='publishTestBuild'?t('The test signature is missing or expired. Upload a newly signed build to share it.','Тестового підпису немає або строк його дії минув. Завантажте нову підписану збірку.')
  :action==='createInvite'?t('Could not create a link. Check the list of active links.','Не вдалося створити посилання. Перевірте список активних посилань.')
  :t('This item has changed. Refresh the test group and try again.','Дані змінилися. Оновіть тестову групу й спробуйте ще раз.'))
 if(!r.ok)throw Error(t('Could not complete the request. Try again.','Не вдалося виконати запит. Спробуйте ще раз.'))
 const data=await r.json()
 return data.developer as T|undefined
}
