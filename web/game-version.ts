// Arclet uses three unsigned bytes in a packed 24-bit game version.
const maximum=0xffffff
export function packedGameVersion(value:unknown):value is number{
 return typeof value==='number'&&Number.isInteger(value)&&value>=0&&value<=maximum
}
export function parseGameVersion(value:unknown):number|undefined{
 if(typeof value!=='string'||!/^\d{1,3}\.\d{1,3}\.\d{1,3}$/.test(value))return
 const parts=value.split('.').map(Number)
 if(parts.every(part=>part<=255))return parts.reduce((sum,part)=>sum*256+part,0)
}
export function formatGameVersion(value:unknown):string{
 return packedGameVersion(value)?[value>>>16,value>>>8&255,value&255].join('.'):'—'
}
export function hasGameUpdate(installed:unknown,available:unknown):boolean{
 return packedGameVersion(installed)&&packedGameVersion(available)&&installed<available
}
