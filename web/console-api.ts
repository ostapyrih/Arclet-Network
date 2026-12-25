import {apiFetch} from './api'
import {t} from './language'

export async function consoleApi(op:string,body:object={}){
 const r=await apiFetch('/api/v1/id/'+op,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)})
 if(!r.ok)throw Error(op==='console-unlink'
   ?r.status===409?t('The linked players changed. Reopen this dialog and try again.','Склад гравців змінився. Відкрийте це вікно ще раз.'):
    t('Could not unlink the console or check its players. Please try again.','Не вдалося відв’язати консоль або перевірити її гравців. Спробуйте ще раз.')
   :op==='console-name'
   ?t('Could not rename the console. Check the name and your session.','Не вдалося перейменувати консоль. Перевірте назву й сеанс.')
   :op==='storage-preference'
   ?r.status===409?t('The storage setting changed. Refresh the console and try again.','Налаштування сховища змінилося. Онови дані консолі й спробуй ще раз.'):
    t('The console must sync before the setting can be changed.','Щоб змінити налаштування, спершу синхронізуй консоль.')
   :op==='enqueue'&&r.status===412?t('The Store catalog changed. Reopen this listing before installing.','Каталог Store змінився. Відкрий сторінку гри ще раз перед встановленням.')
   :op==='enqueue'&&r.status===503?t('The signed Store catalog is unavailable. Try again later.','Підписаний каталог Store недоступний. Спробуй пізніше.')
   :op==='enqueue'&&r.status===422?t('The console cannot use this storage or already has this game.','Консоль не може використати це сховище або вже має цю гру.')
   :r.status===409?t('This game already has an active job.','Для цієї гри вже є активне завдання.'):t('Check your session and the job queue.','Перевірте сеанс і чергу завдань.'))
 return r.json()
}
