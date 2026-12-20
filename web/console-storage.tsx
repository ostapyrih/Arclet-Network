import {t} from './language'
import type {Device,StorageVolume} from './console-data'

function validBytes(n:unknown):n is number{
 return typeof n==='number'&&Number.isSafeInteger(n)&&n>=0
}
function capacity(volume:StorageVolume|undefined){
 if(volume?.state==='mounted'&&validBytes(volume.free)&&validBytes(volume.total)&&volume.total>0&&volume.free<=volume.total)
  return {free:volume.free,total:volume.total}
}
function stateLabel(volume:StorageVolume|undefined){
 if(!volume)return
 if(volume.state==='unavailable')return t('Unavailable','Недоступно')
 if(volume.state==='needs_format')return t('Not formatted','Не відформатовано')
 return t('Unknown','Невідомо')
}
function measure(n:number){
 const units=[t('B','Б'),t('KiB','КіБ'),t('MiB','МіБ'),t('GiB','ГіБ'),t('TiB','ТіБ'),t('PiB','ПіБ')]
 let i=0
 while(n>=1024&&i<units.length-1){n/=1024;i++}
 return {amount:new Intl.NumberFormat(t('en','uk'),{maximumFractionDigits:1}).format(n),unit:units[i]}
}
function unit({amount,unit}:{amount:string,unit:string}){return amount+' '+unit}
function fullCapacity(free:number,total:number){
 const left=unit(measure(free)),right=unit(measure(total))
 return t(left+' free of '+right,left+' вільно з '+right)
}

export function InternalFreeSpace({device:d}:{device:Device}){
 const volume=d.storage?.internal,space=capacity(volume)
 // Older firmware only reports free bytes for its default volume. Keep the
 // old Free space reading, without claiming it measured the internal disk.
 const legacy=!d.storage&&d.firmware&&validBytes(d.free)?d.free:undefined
 const free=space?.free??legacy
 const description=space?fullCapacity(space.free,space.total):
  legacy!==undefined?t('Reported free space on the console’s default storage.','Вільне місце за даними типового сховища консолі.'):undefined
 return <div><small>{t('Free space','Вільне місце')}</small>
  <strong title={description}>{free!==undefined?Math.floor(free/1024)+t(' KiB',' КіБ'):stateLabel(volume)??'—'}</strong></div>
}

export function SDCardSpace({device:d}:{device:Device}){
 const volume=d.storage?.sd,space=capacity(volume)
 const free=space&&measure(space.free),total=space&&measure(space.total)
 const ratio=free&&total?(free.unit===total.unit?free.amount:unit(free))+' / '+unit(total):undefined
 const description=space?fullCapacity(space.free,space.total):!volume?t('Capacity not reported','Обсяг не повідомлено'):undefined
 return <div><small>{t('SD Card','SD-карта')}</small>
  <strong title={description}>{ratio?ratio+t(' free',' вільно'):stateLabel(volume)??'—'}</strong></div>
}
