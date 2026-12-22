import {t} from './language'
import type {InstallTarget} from './install-placement'
export type GameStoragePolicy='ask'|InstallTarget
export type GameStorage={policy:GameStoragePolicy,revision:number,pending?:{policy:GameStoragePolicy,revision:number},conflict?:boolean}

export type Job={id:number,operation:string,state:string,game:string,title?:string,format?:string,runtime?:string,storage_target?:InstallTarget,package_bytes?:number,nick:string,detail:string}
export type StorageVolume={state:"mounted"|"unavailable"|"unknown"|"needs_format",total?:number,free?:number}
export type Device={canPlace?:boolean,canChangeGameStorage?:boolean,gameStorage?:GameStorage,storage?:{internal:StorageVolume,sd:StorageVolume},storageSeen?:string,number:number,name?:string,emulator?:boolean,serial?:string|null,developer?:"allowed"|"revoked",owner:boolean,online:boolean,firmware:string,free:number,games:Record<string,number>,titles?:Record<string,string>,java_media?:Record<string,{icon?:string;cover?:boolean}>,queue:Job[]}
export const labels:Record<string,string>={test:t('Private test','Приватний тест'),import:t('Import Game','Імпорт гри'),pending:t('Awaiting owner approval','Очікує підтвердження власника'),queued:t('Queued','У черзі'),running:t('In progress','Виконується'),install:t('Install','Встановити'),remove:t('Uninstall','Видалити'),update:t('Update','Оновити')}
export const size=(n:number)=>Math.ceil(n/1024)+' KiB'
export const consoleLabel=(d:{number:number,name?:string})=>d.name||`Arclet ${d.number}`
export const activeJob=(j:Job)=>['pending','queued','running'].includes(j.state)
export const hasJob=(d:Device,game:string)=>d.queue.some(j=>j.game===game&&activeJob(j))
