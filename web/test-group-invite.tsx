import {pageURL} from './site-hosts'
import {useRef,useState} from 'react'
import {t} from './language'
import {testGroupAction,validTestInvite} from './test-group-api'

export function TesterInvite({token,nick}:{token:string;nick?:string}){
 const [game,setGame]=useState('')
 const [pending,setPending]=useState(false)
 const [error,setError]=useState('')
 const busy=useRef(false)
 async function accept(){
  if(!nick||!validTestInvite(token)||busy.current||game)return
  busy.current=true
  setPending(true);setError('')
  try{
   const result=await testGroupAction<{game:string}>('acceptInvite',{code:token})
   if(!result?.game)throw Error(t('Could not confirm your membership. Check the Developer Console.','Не вдалося підтвердити участь. Перевірте кабінет розробника.'))
   setGame(result.game)
  }catch(e){setError(e instanceof Error?e.message:t('Could not join the test group.','Не вдалося приєднатися до тестової групи.'))}
  finally{busy.current=false;setPending(false)}
 }
 return <div className="identity"><section>
  {game?<><h1>{t('You joined the test group','Ви приєдналися до тестової групи')}</h1>
   <p>{t('You can now download builds shared with the group.','Тепер ви можете завантажувати збірки, доступні групі.')}</p>
   <a className="cta" href={pageURL('/developer/games/'+encodeURIComponent(game)+'/?view=builds')}>{t('Open test builds','Відкрити тестові збірки')}</a></>:
   <><h1>{t('Test group invitation','Запрошення до тестової групи')}</h1>
    {!validTestInvite(token)?<p>{t('This invitation link is incomplete. Ask the developer for a new one.','У посиланні бракує даних. Попросіть у розробника нове запрошення.')}</p>:
     <><p>{t('Join as @','Приєднатися як @')}{nick}{t(' to get access to builds shared by the developer.',' й отримати доступ до збірок, якими поділився розробник.')}</p>
      <button type="button" disabled={pending} onClick={()=>void accept()}>{pending?t('Joining…','Приєднуємо…'):t('Accept invitation','Прийняти запрошення')}</button>
      {error&&<p role="alert">{error}</p>}
     </>}
   </>}
 </section></div>
}
