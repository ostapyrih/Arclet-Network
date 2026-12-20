import React from 'react'
import {t} from './language'
import type {Device,StorageVolume} from './console-data'

function bytes(n:number) {
 const units=['B','KiB','MiB','GiB','TiB','PiB']
 let i=0
 while(n>=1024&&i<units.length-1){n/=1024;i++}
 return new Intl.NumberFormat(undefined,{maximumFractionDigits:1}).format(n)+' '+units[i]
}
function value(v:StorageVolume){
 if(v.state==='mounted' && v.free!==undefined && v.total!==undefined)
  return t(bytes(v.free)+' free of '+bytes(v.total),bytes(v.free)+' вільно з '+bytes(v.total))
 if(v.state==='needs_format')return t('Not formatted','Не відформатовано')
 if(v.state==='unavailable')return t('Unavailable','Недоступно')
 return t('Capacity unknown','Обсяг невідомий')
}
export function DeviceStorage({device:d}:{device:Device}){
 if(!d.storage)return <div><small>{t('Free on default game storage','Вільно в типовому сховищі ігор')}</small><strong>{d.firmware?bytes(d.free):'—'}</strong></div>
 const last=d.storageSeen?new Date(d.storageSeen):null
 return <div><small>{t('Console storage','Сховище консолі')}</small>
 {([['internal',t('Internal','Внутрішнє')],['sd','SD']] as const).map(([id,label])=><strong key={id}>{label}: {value(d.storage![id])}</strong>)}
 {last&&Number.isFinite(last.getTime())&&<small>{t('Last reported','Останнє оновлення')}: <time dateTime={d.storageSeen}>{last.toLocaleString()}</time></small>}
 </div>
}
