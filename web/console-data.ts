import {t} from './language'

export type Job={id:number,operation:string,state:string,game:string,title?:string,nick:string,detail:string}
export type Device={number:number,name?:string,emulator?:boolean,serial?:string|null,owner:boolean,online:boolean,firmware:string,free:number,games:Record<string,number>,titles?:Record<string,string>,java_media?:Record<string,{icon?:string;cover?:boolean}>,queue:Job[]}
export const labels:Record<string,string>={test:t('Private test','Приватний тест'),import:t('Import Java ME','Імпорт Java ME'),pending:t('Awaiting owner approval','Очікує підтвердження власника'),queued:t('Queued','У черзі'),running:t('In progress','Виконується'),install:t('Install','Встановити'),remove:t('Uninstall','Видалити'),update:t('Update','Оновити')}
export const size=(n:number)=>Math.ceil(n/1024)+' KiB'
export const consoleLabel=(d:{number:number,name?:string})=>d.name||`Arclet ${d.number}`
export const activeJob=(j:Job)=>['pending','queued','running'].includes(j.state)
export const hasJob=(d:Device,game:string)=>d.queue.some(j=>j.game===game&&activeJob(j))
