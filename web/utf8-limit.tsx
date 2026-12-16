import {t} from './language'

const encoder=new TextEncoder()
export const utf8Bytes=(value:string)=>encoder.encode(value).byteLength

export function ByteLimit({id,bytes,limit,compact=false,error}:{id:string;bytes:number;limit:number;compact?:boolean;error?:string}){
 const over=bytes>limit
 return <small id={id} role={over?'alert':undefined} className={over?'excess':undefined}>
  {over&&error?error:<>{bytes}{compact?'/':' / '}{limit} {t('bytes','байтів')}</>}
 </small>
}
